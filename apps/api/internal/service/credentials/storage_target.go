package credentials

// 迁移目标对象存储的连通性探测：写一个测试对象→读回→删掉；参数不全或写不进去要在探测阶段暴露。

import (
	"context"
	"fmt"
	"strings"

	"github.com/lau6code/lc-base/apps/api/internal/service/faults"
	servicesegment "github.com/lau6code/lc-base/apps/api/internal/service/segment"
	"github.com/lau6code/lc-base/apps/api/internal/storage"
)

// TestStorageTargetS3 探测迁移目标对象存储的连通性；两把钥匙可以都不给，走环境变量 / 实例角色。
func TestStorageTargetS3(ctx context.Context, in servicesegment.StorageS3Input) error {
	view := S3ConnView{
		Endpoint:  strings.TrimSpace(in.Endpoint),
		Region:    strings.TrimSpace(in.Region),
		Bucket:    strings.TrimSpace(in.Bucket),
		PathStyle: in.PathStyle,
	}
	if in.AccessKey != nil {
		view.AccessKey = *in.AccessKey
	}
	if in.SecretKey != nil {
		view.SecretKey = *in.SecretKey
	}
	if view.Endpoint == "" {
		return fmt.Errorf("%w: 需要对象存储地址（storage.s3.endpoint）", faults.ErrInvalidConnParams)
	}
	if view.Bucket == "" {
		return fmt.Errorf("%w: 需要桶名（storage.s3.bucket）", faults.ErrInvalidConnParams)
	}
	// 桶名不合法是参数错，先自己校验，别让 SDK 的无错误码报错混进探测分类。
	if err := storage.ValidateBucketName(view.Bucket); err != nil {
		return fmt.Errorf("%w: %w", faults.ErrInvalidConnParams, err)
	}
	// 只给一半钥匙是填错参数，不是「钥匙不对」：成对校验放在探测之前。
	hasAccess := strings.TrimSpace(view.AccessKey) != ""
	hasSecret := strings.TrimSpace(view.SecretKey) != ""
	if hasAccess != hasSecret {
		return fmt.Errorf("%w: access key 与 secret key 必须成对给（storage.s3.access_key / storage.s3.secret_key）",
			faults.ErrInvalidConnParams)
	}
	return probeS3(ctx, view)
}
