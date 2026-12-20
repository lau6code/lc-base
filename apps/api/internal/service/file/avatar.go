// Package file 是文件、头像与站点图标的存取，共用一套存储后端（本地目录或对象存储）。

package file

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// MaxAvatarBytes 是头像大小上限（2 MiB），刻意做成常量而非设置项。
const MaxAvatarBytes int64 = 2 << 20

const avatarSniffBytes = 512

// avatarTypes 只认嗅探出的类型，不采信 Content-Type：伪装成图片的 HTML 会在浏览器里执行。
var avatarTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
}

var ()

type AvatarService struct {
	db     *store.DB
	files  *FileService
	logger *slog.Logger
	// initErr 是构造时缺依赖留下的错误，每个方法先返回它。
	initErr error
}

type AvatarServiceOptions struct {
	DB     *store.DB
	Files  *FileService
	Logger *slog.Logger
}

func NewAvatarService(o AvatarServiceOptions) *AvatarService {
	s := &AvatarService{db: o.DB, files: o.Files, logger: o.Logger}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	switch {
	case s.db == nil:
		s.initErr = errors.New("头像服务缺少数据库句柄")
	case s.files == nil:
		s.initErr = errors.New("头像服务缺少文件服务")
	}
	return s
}

// Set 上传并设置头像：先传新文件再改引用最后删旧文件，避免引用指向未写完的文件；size 仅用于提前拒绝超限。
func (s *AvatarService) Set(ctx context.Context, userID int64, filename string, r io.Reader, size int64) (*domain.User, error) {
	if s.initErr != nil {
		return nil, s.initErr
	}
	if r == nil {
		return nil, fmt.Errorf("%w: 头像内容流是空的", faults.ErrAvatarInvalidType)
	}
	if size <= 0 {
		return nil, fmt.Errorf("%w: 头像文件是空的", faults.ErrAvatarInvalidType)
	}
	if size > MaxAvatarBytes {
		return nil, fmt.Errorf("%w: %d 字节，上限 %d 字节", faults.ErrAvatarTooLarge, size, MaxAvatarBytes)
	}

	// 按内容嗅探类型而非声明；上限已卡住，整体读入内存避免头部与剩余字节拼接错位。
	data, err := io.ReadAll(io.LimitReader(r, MaxAvatarBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读头像内容: %w", err)
	}
	if int64(len(data)) > MaxAvatarBytes {
		return nil, fmt.Errorf("%w: 实际内容超过上限 %d 字节", faults.ErrAvatarTooLarge, MaxAvatarBytes)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: 读不到文件头", faults.ErrAvatarInvalidType)
	}
	head := data
	if len(head) > avatarSniffBytes {
		head = head[:avatarSniffBytes]
	}
	contentType := http.DetectContentType(head)
	if !avatarTypes[contentType] {
		return nil, fmt.Errorf("%w: 嗅探到的是 %s", faults.ErrAvatarInvalidType, contentType)
	}

	u, err := s.db.UserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, userID)
		}
		return nil, fmt.Errorf("查用户 %d: %w", userID, err)
	}

	f, err := s.files.Upload(ctx, filename, contentType,
		bytes.NewReader(data), int64(len(data)), userID)
	if err != nil {
		return nil, fmt.Errorf("上传用户 %d 的头像: %w", userID, err)
	}
	if err := s.db.UpdateUserAvatar(ctx, userID, &f.ID, &userID); err != nil {
		// 引用没改成，新文件就成了没人指向的垃圾：删掉它，不留半截状态。
		if derr := s.files.Delete(ctx, f.ID, u); derr != nil {
			s.logger.Error("设置头像失败后删除新上传的文件失败", "file_id", f.ID, "err", derr)
			return nil, errors.Join(fmt.Errorf("设置用户 %d 的头像: %w", userID, err),
				fmt.Errorf("清理新上传的文件 %d: %w", f.ID, derr))
		}
		return nil, fmt.Errorf("设置用户 %d 的头像: %w", userID, err)
	}

	// 旧头像不再被引用即删除；清理失败要报出，让调用方手动处理。
	if u.AvatarFileID != nil && *u.AvatarFileID != f.ID {
		if derr := s.files.Delete(ctx, *u.AvatarFileID, u); derr != nil {
			s.logger.Error("删除旧头像文件失败", "user_id", userID, "file_id", *u.AvatarFileID, "err", derr)
			return nil, fmt.Errorf("新头像已生效，但旧头像文件 %d 清理失败: %w", *u.AvatarFileID, derr)
		}
	}

	u.AvatarFileID = &f.ID
	return u, nil
}

// Clear 清空头像并删除原文件；本来就没有头像时直接成功（幂等）。
func (s *AvatarService) Clear(ctx context.Context, userID int64) error {
	if s.initErr != nil {
		return s.initErr
	}
	u, err := s.db.UserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, userID)
		}
		return fmt.Errorf("查用户 %d: %w", userID, err)
	}
	if u.AvatarFileID == nil {
		return nil
	}
	old := *u.AvatarFileID
	// 先断引用再删文件，避免留下指向已删文件的 id（数据库无外键）。
	if err := s.db.UpdateUserAvatar(ctx, userID, nil, &userID); err != nil {
		return fmt.Errorf("清空用户 %d 的头像: %w", userID, err)
	}
	if err := s.files.Delete(ctx, old, u); err != nil {
		s.logger.Error("清空头像后删除头像文件失败", "user_id", userID, "file_id", old, "err", err)
		return fmt.Errorf("头像引用已清空，但头像文件 %d 清理失败: %w", old, err)
	}
	return nil
}

func (s *AvatarService) Open(ctx context.Context, userID int64) (io.ReadCloser, *domain.File, error) {
	if s.initErr != nil {
		return nil, nil, s.initErr
	}
	u, err := s.db.UserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, fmt.Errorf("%w: 用户 %d", faults.ErrUserNotFound, userID)
		}
		return nil, nil, fmt.Errorf("查用户 %d: %w", userID, err)
	}
	if u.AvatarFileID == nil {
		return nil, nil, fmt.Errorf("%w: 用户 %d", faults.ErrAvatarNotFound, userID)
	}
	rc, f, err := s.files.Open(ctx, *u.AvatarFileID)
	if err != nil {
		return nil, nil, fmt.Errorf("打开用户 %d 的头像: %w", userID, err)
	}
	return rc, f, nil
}
