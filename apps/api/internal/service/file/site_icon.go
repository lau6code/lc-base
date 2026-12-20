package file

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

// MaxSiteIconBytes 是站点图标上限（256 KiB），常量而非设置项：放开等于开放写盘。
const MaxSiteIconBytes int64 = 256 << 10

const siteIconSniffBytes = 512

// siteIconFileName 是文件服务里的固定名字：图标是站点资源，不用上传文件名。
const siteIconFileName = "site-icon"

// siteIconExtensions 由嗅探出的类型决定扩展名，不采信上传文件名。
var siteIconExtensions = map[string]string{
	"image/png":     ".png",
	"image/x-icon":  ".ico",
	"image/jpeg":    ".jpg",
	"image/gif":     ".gif",
	"image/webp":    ".webp",
	"image/svg+xml": ".svg",
}

// siteIconTypes 只认嗅探出的类型，不采信 Content-Type：伪装成图片的 HTML 会在浏览器里执行。
var siteIconTypes = map[string]bool{
	"image/png":    true,
	"image/x-icon": true,
	"image/jpeg":   true,
	"image/gif":    true,
	"image/webp":   true,
	// SVG 走单独判定：http.DetectContentType 认不出它（回 text/plain）。
	"image/svg+xml": true,
}

type SiteIconService struct {
	db     *store.DB
	files  *FileService
	logger *slog.Logger
	// initErr 是构造时缺依赖留下的错误，每个方法先返回它。
	initErr error
}

type SiteIconServiceOptions struct {
	DB     *store.DB
	Files  *FileService
	Logger *slog.Logger
}

func NewSiteIconService(o SiteIconServiceOptions) *SiteIconService {
	s := &SiteIconService{db: o.DB, files: o.Files, logger: o.Logger}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	switch {
	case s.db == nil:
		s.initErr = errors.New("图标服务缺少数据库句柄")
	case s.files == nil:
		s.initErr = errors.New("图标服务缺少文件服务")
	}
	return s
}

type SiteIcon struct {
	FileID         int64
	ContentType    string
	SizeBytes      int64
	ChecksumSHA256 string
	UpdatedAt      int64
}

// Upload 上传并替换站点图标；按内容嗅探类型，先传新文件再改引用最后删旧文件。
func (s *SiteIconService) Upload(ctx context.Context, r io.Reader, size int64, actorID int64) (*SiteIcon, error) {
	if s.initErr != nil {
		return nil, s.initErr
	}
	if r == nil {
		return nil, fmt.Errorf("%w: 图标内容流是空的", faults.ErrSiteIconInvalidType)
	}
	if size <= 0 {
		return nil, fmt.Errorf("%w: 图标文件是空的", faults.ErrSiteIconInvalidType)
	}
	if size > MaxSiteIconBytes {
		return nil, fmt.Errorf("%w: %d 字节，上限 %d 字节", faults.ErrSiteIconTooLarge, size, MaxSiteIconBytes)
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxSiteIconBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读图标内容: %w", err)
	}
	if int64(len(data)) > MaxSiteIconBytes {
		return nil, fmt.Errorf("%w: 实际内容超过上限 %d 字节", faults.ErrSiteIconTooLarge, MaxSiteIconBytes)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: 读不到文件头", faults.ErrSiteIconInvalidType)
	}
	contentType, err := detectSiteIconType(data)
	if err != nil {
		return nil, err
	}

	// 旧图标的文件 id：换完要删掉它，否则文件列表里堆一串没人用的图标。
	oldFileID, err := s.currentFileID(ctx)
	if err != nil && !errors.Is(err, faults.ErrSiteIconNotFound) {
		return nil, err
	}

	f, err := s.files.Upload(ctx, siteIconFileName+siteIconExtensions[contentType], contentType,
		bytes.NewReader(data), int64(len(data)), actorID)
	if err != nil {
		return nil, fmt.Errorf("上传站点图标: %w", err)
	}
	if err := s.db.PutSiteIcon(ctx, f.ID, &actorID); err != nil {
		// 引用没改成，新文件就成了没人指向的垃圾：删掉它，不留半截状态。
		if derr := s.files.Delete(ctx, f.ID, &domain.User{ID: actorID}); derr != nil {
			s.logger.Error("换站点图标失败后删除新上传的文件失败", "file_id", f.ID, "err", derr)
			return nil, errors.Join(fmt.Errorf("写站点图标引用: %w", err),
				fmt.Errorf("清理新上传的文件 %d: %w", f.ID, derr))
		}
		return nil, fmt.Errorf("写站点图标引用: %w", err)
	}

	// 旧图标不再引用即删除；清理失败要报出，让调用方手动处理。
	if oldFileID != 0 && oldFileID != f.ID {
		if derr := s.files.Delete(ctx, oldFileID, &domain.User{ID: actorID}); derr != nil {
			s.logger.Error("删除旧站点图标文件失败", "file_id", oldFileID, "err", derr)
			return nil, fmt.Errorf("新图标已生效，但旧图标文件 %d 清理失败: %w", oldFileID, derr)
		}
	}

	return s.Current(ctx)
}

// Delete 删掉自定义图标回到内置默认；以管理员身份删文件才过得了属主/管理员校验。
func (s *SiteIconService) Delete(ctx context.Context, actorID int64) error {
	if s.initErr != nil {
		return s.initErr
	}
	fileID, err := s.currentFileID(ctx)
	if err != nil {
		if errors.Is(err, faults.ErrSiteIconNotFound) {
			return faults.ErrSiteIconNotFound
		}
		return err
	}
	// 先断引用再删文件，避免留下指向已删文件的 id（数据库无外键）。
	if err := s.db.DeleteSiteIcon(ctx); err != nil {
		return fmt.Errorf("清空站点图标引用: %w", err)
	}
	if err := s.files.Delete(ctx, fileID, &domain.User{ID: actorID}); err != nil {
		return fmt.Errorf("站点图标引用已清空，但图标文件 %d 清理失败: %w", fileID, err)
	}
	return nil
}

// Current 读当前自定义图标；无则返回 faults.ErrSiteIconNotFound。
func (s *SiteIconService) Current(ctx context.Context) (*SiteIcon, error) {
	if s.initErr != nil {
		return nil, s.initErr
	}
	fileID, err := s.currentFileID(ctx)
	if err != nil {
		if errors.Is(err, faults.ErrSiteIconNotFound) {
			return nil, faults.ErrSiteIconNotFound
		}
		return nil, err
	}
	f, err := s.files.Get(ctx, fileID)
	if err != nil {
		return nil, err
	}
	return &SiteIcon{
		FileID:         f.ID,
		ContentType:    f.ContentType,
		SizeBytes:      f.SizeBytes,
		ChecksumSHA256: f.ChecksumSHA256,
		UpdatedAt:      f.UpdatedAt,
	}, nil
}

func (s *SiteIconService) Open(ctx context.Context) (io.ReadCloser, *SiteIcon, error) {
	if s.initErr != nil {
		return nil, nil, s.initErr
	}
	icon, err := s.Current(ctx)
	if err != nil {
		return nil, nil, err
	}
	rc, f, err := s.files.Open(ctx, icon.FileID)
	if err != nil {
		return nil, nil, err
	}
	icon.SizeBytes = f.SizeBytes
	icon.ChecksumSHA256 = f.ChecksumSHA256
	return rc, icon, nil
}

func (s *SiteIconService) currentFileID(ctx context.Context) (int64, error) {
	fileID, err := s.db.GetSiteIcon(ctx)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return 0, faults.ErrSiteIconNotFound
		}
		return 0, fmt.Errorf("读站点图标: %w", err)
	}
	return fileID, nil
}

// detectSiteIconType 判定图标类型；SVG 单独判且必须开头就是 <svg 或 <?xml，防止 HTML 嵌 <svg 混入。
func detectSiteIconType(data []byte) (string, error) {
	head := data
	if len(head) > siteIconSniffBytes {
		head = head[:siteIconSniffBytes]
	}
	trimmed := strings.TrimLeft(strings.TrimPrefix(string(head), "\ufeff"), " \t\r\n")
	if strings.HasPrefix(trimmed, "<svg") ||
		(strings.HasPrefix(trimmed, "<?xml") && strings.Contains(trimmed, "<svg")) {
		return "image/svg+xml", nil
	}
	contentType := http.DetectContentType(head)
	if !siteIconTypes[contentType] {
		return "", fmt.Errorf("%w: 嗅探出的类型是 %s", faults.ErrSiteIconInvalidType, contentType)
	}
	return contentType, nil
}
