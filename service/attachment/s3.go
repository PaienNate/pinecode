package attachment

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	aferos3 "github.com/fclairamb/afero-s3"
	"github.com/spf13/afero"
)

// S3Config S3 存储配置
type S3Config struct {
	Enabled   bool   `json:"enabled" yaml:"enabled"`
	Endpoint  string `json:"endpoint" yaml:"endpoint"`   // S3 端点，如 https://xxx.r2.cloudflarestorage.com
	Region    string `json:"region" yaml:"region"`       // 区域，如 auto
	Bucket    string `json:"bucket" yaml:"bucket"`       // 存储桶名称
	AccessKey string `json:"accessKey" yaml:"accessKey"` // Access Key
	SecretKey string `json:"secretKey" yaml:"secretKey"` // Secret Key
	Token     string `json:"token" yaml:"token"`         // 临时 Token（可选）
}

// NewS3Fs 创建 S3 文件系统
func NewS3Fs(cfg *S3Config) (afero.Fs, error) {
	if cfg.Region == "" {
		cfg.Region = "auto" // Cloudflare R2 使用 auto
	}

	ctx := context.Background()

	// 加载 AWS 配置
	awsCfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion(cfg.Region),
		config.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, cfg.Token),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("加载 AWS 配置失败: %w", err)
	}

	// 创建 S3 客户端
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(cfg.Endpoint)
		o.UsePathStyle = true // R2 需要
	})

	// 创建 afero S3 文件系统
	fs := aferos3.NewFsFromClient(cfg.Bucket, client)
	return fs, nil
}

// InitS3FileSystem 初始化 S3 文件系统
func InitS3FileSystem(cfg *S3Config) error {
	fs, err := NewS3Fs(cfg)
	if err != nil {
		return err
	}

	appFs = fs
	return nil
}
