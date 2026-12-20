package file

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/lau6code/lc-base/apps/api/internal/domain"
	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	serviceuser "github.com/lau6code/lc-base/apps/api/internal/service/user"
	"github.com/lau6code/lc-base/apps/api/internal/storage"
	"github.com/lau6code/lc-base/apps/api/internal/store"
)

const defaultContentType = "application/octet-stream"

// FileService 管理文件上传、读取、列表与删除；读删按 files 行的 backend 选后端。
type FileService struct {
	db        *store.DB
	storage   func() storage.Storage
	byBackend func(backend string) (storage.Storage, error)
	logger    *slog.Logger
	// initErr 是构造时缺依赖留下的错误，每个方法先返回它。
	initErr error
}

type FileServiceOptions struct {
	DB *store.DB
	// Storage 返回当前后端，只用于上传（读删走 ByBackend，旧后端文件仍在）。
	Storage func() storage.Storage
	// ByBackend 按后端名取后端，找不到必须报错不能回退当前后端（key 空间不同，回退会 404）。
	ByBackend func(backend string) (storage.Storage, error)
	Logger    *slog.Logger
}

func NewFileService(o FileServiceOptions) *FileService {
	s := &FileService{
		db:        o.DB,
		storage:   o.Storage,
		byBackend: o.ByBackend,
		logger:    o.Logger,
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	switch {
	case s.db == nil:
		s.initErr = errors.New("文件服务缺少数据库句柄")
	case s.storage == nil:
		s.initErr = errors.New("文件服务缺少当前存储后端")
	case s.byBackend == nil:
		s.initErr = errors.New("文件服务缺少按后端名取存储的函数")
	}
	return s
}

// Upload 先建 files 行、再写字节、最后回填大小与摘要：db 后端字节挂在 file_id 上，建行与写字节之间的短暂不一致由失败时删行兜住。
func (s *FileService) Upload(ctx context.Context, filename, contentType string, r io.Reader, size int64, uploadedBy int64) (*domain.File, error) {
	if s.initErr != nil {
		return nil, s.initErr
	}
	if err := validateFileName(filename); err != nil {
		return nil, err
	}
	if contentType == "" {
		contentType = defaultContentType
	}
	if size < 0 {
		return nil, fmt.Errorf("上传文件 %q 的大小非法: %d", filename, size)
	}
	if uploadedBy <= 0 {
		return nil, fmt.Errorf("上传文件 %q 的上传者 id 非法: %d", filename, uploadedBy)
	}
	if r == nil {
		return nil, fmt.Errorf("上传文件 %q 的内容流是空的", filename)
	}
	if _, err := s.db.UserByID(ctx, uploadedBy); err != nil {
		return nil, fmt.Errorf("查上传者 %d: %w", uploadedBy, err)
	}
	st := s.storage()
	if st == nil {
		return nil, errors.New("当前存储后端是空的")
	}

	// 对象键由服务端生成，文件名只作元数据。
	key := storage.GenerateKey(time.Now())

	row := &domain.File{
		StorageKey:     key,
		Backend:        st.Driver(),
		Filename:       filename,
		ContentType:    contentType,
		SizeBytes:      0,
		ChecksumSHA256: "",
		CreatedBy:      &uploadedBy,
		UpdatedBy:      &uploadedBy,
	}
	if err := s.db.CreateFile(ctx, row, &uploadedBy); err != nil {
		return nil, fmt.Errorf("建文件行: %w", err)
	}

	// FileID 必填（db 后端靠它挂字节）；SkipMetadata 留 false 使内容与元数据同事务更新。
	checksum, err := st.Put(ctx, key, r, size, storage.PutMeta{FileID: row.ID, ActorID: &uploadedBy})
	if err != nil {
		return nil, s.abortUpload(ctx, st, key, row.ID, false, fmt.Errorf("写文件 %q 的内容: %w", filename, err))
	}

	// 必须回填真实大小与摘要，否则迁移会因空摘要与源数据不符而中止。
	if err := s.db.UpdateFileMeta(ctx, row.ID, size, checksum, &uploadedBy); err != nil {
		return nil, s.abortUpload(ctx, st, key, row.ID, true, fmt.Errorf("回填文件 %d 的元数据: %w", row.ID, err))
	}

	row.SizeBytes = size
	row.ChecksumSHA256 = checksum
	row.UpdatedAt = row.CreatedAt
	return row, nil
}

func (s *FileService) Get(ctx context.Context, id int64) (*domain.File, error) {
	if s.initErr != nil {
		return nil, s.initErr
	}
	f, err := s.db.FileByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: 文件 %d", faults.ErrFileNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("查文件 %d: %w", id, err)
	}
	return f, nil
}

func (s *FileService) Open(ctx context.Context, id int64) (io.ReadCloser, *domain.File, error) {
	if s.initErr != nil {
		return nil, nil, s.initErr
	}
	f, err := s.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	st, err := s.backendFor(f.Backend)
	if err != nil {
		return nil, nil, err
	}
	rc, err := st.Get(ctx, f.StorageKey)
	if err != nil {
		// 元数据在、字节缺失是服务端不一致故障，不能转成 faults.ErrFileNotFound。
		return nil, nil, fmt.Errorf("打开文件 %d 的内容: %w", id, err)
	}
	return rc, f, nil
}

// List 分页列文件；createdBy 非 nil 时只列该用户上传的文件。
func (s *FileService) List(ctx context.Context, page, pageSize int, createdBy *int64) ([]domain.File, int, error) {
	if s.initErr != nil {
		return nil, 0, s.initErr
	}
	files, total, err := s.db.ListFiles(ctx, page, pageSize, createdBy)
	if err != nil {
		return nil, 0, fmt.Errorf("列文件: %w", err)
	}
	return files, total, nil
}

// Delete 删除文件（仅本人或管理员）；先删字节再删元数据，字节失败不删元数据。
func (s *FileService) Delete(ctx context.Context, id int64, actor *domain.User) error {
	if s.initErr != nil {
		return s.initErr
	}
	if actor == nil {
		return fmt.Errorf("%w: 没有操作者", faults.ErrFileForbidden)
	}
	f, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.checkDeletePermission(ctx, f, actor); err != nil {
		return err
	}
	st, err := s.backendFor(f.Backend)
	if err != nil {
		return err
	}
	if err := st.Delete(ctx, f.StorageKey); err != nil {
		return fmt.Errorf("删文件 %d 的内容: %w", id, err)
	}
	if err := s.db.DeleteFile(ctx, id); err != nil {
		return fmt.Errorf("删文件 %d 的元数据: %w", id, err)
	}
	return nil
}

func (s *FileService) checkDeletePermission(ctx context.Context, f *domain.File, actor *domain.User) error {
	if f.CreatedBy != nil && *f.CreatedBy == actor.ID {
		return nil
	}
	// 角色每次从库里重读：调用方传入的 User 角色可能已变或为空。
	u, err := s.db.UserByID(ctx, actor.ID)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%w: 用户 %d 不存在", faults.ErrFileForbidden, actor.ID)
	}
	if err != nil {
		return fmt.Errorf("查操作者 %d: %w", actor.ID, err)
	}
	u.Roles, err = s.db.UserRoleKeys(ctx, actor.ID)
	if err != nil {
		return fmt.Errorf("查操作者 %d 的角色: %w", actor.ID, err)
	}
	if slices.Contains(u.Roles, serviceuser.AdminRoleKey) {
		return nil
	}
	return fmt.Errorf("%w: 用户 %d 不是文件 %d 的属主，也不是管理员", faults.ErrFileForbidden, actor.ID, f.ID)
}

func (s *FileService) backendFor(backend string) (storage.Storage, error) {
	st, err := s.byBackend(backend)
	if err != nil {
		return nil, fmt.Errorf("取 %q 后端的存储: %w", backend, err)
	}
	if st == nil {
		return nil, fmt.Errorf("取 %q 后端的存储: 句柄是空的", backend)
	}
	return st, nil
}

// abortUpload 清理上传失败后的残留；bytesWritten 为真才删对象，清理用独立 context 保证请求取消后仍执行。
func (s *FileService) abortUpload(ctx context.Context, st storage.Storage, key string, id int64, bytesWritten bool, cause error) error {
	cleanupCtx := context.WithoutCancel(ctx)
	if bytesWritten {
		if err := st.Delete(cleanupCtx, key); err != nil {
			s.logger.Error("上传失败后删除后端对象失败", "key", key, "file_id", id, "err", err)
			cause = errors.Join(cause, fmt.Errorf("清理失败上传的对象 %q: %w", key, err))
		}
	}
	if err := s.db.DeleteFile(cleanupCtx, id); err != nil {
		s.logger.Error("上传失败后删除文件行失败", "file_id", id, "err", err)
		cause = errors.Join(cause, fmt.Errorf("清理失败上传的文件行 %d: %w", id, err))
	}
	return cause
}

// validateFileName 挡住路径分隔符：文件名会原样回显，外观像路径易误导。
func validateFileName(filename string) error {
	if filename == "" {
		return errors.New("文件名不能为空")
	}
	if strings.ContainsAny(filename, `/\`) {
		return fmt.Errorf("文件名 %q 不能含路径分隔符", filename)
	}
	return nil
}
