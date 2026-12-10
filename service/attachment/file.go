package attachment

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/afero"
	"golang.org/x/crypto/blake2s"

	"auth/model"
	"auth/utils"
)

var (
	appFs       afero.Fs
	fsConfig    *FSConfig
	copyBufPool = sync.Pool{
		New: func() interface{} {
			return make([]byte, 4096)
		},
	}
)

// FSConfig 文件系统配置
type FSConfig struct {
	TempDir   string
	UploadDir string
	S3        *S3Config // 如果配置 S3，则使用 S3 存储
}

// InitFileSystem 初始化文件系统
func InitFileSystem(cfg *FSConfig) error {
	if cfg == nil {
		cfg = &FSConfig{
			TempDir:   "./data/temp",
			UploadDir: "./data/upload",
		}
	}
	if cfg.TempDir == "" {
		cfg.TempDir = "./data/temp"
	}
	if cfg.UploadDir == "" {
		cfg.UploadDir = "./data/upload"
	}
	fsConfig = cfg

	// 如果配置了 S3，使用 S3 存储
	if cfg.S3 != nil && cfg.S3.Enabled {
		return InitS3FileSystem(cfg.S3)
	}

	// 否则使用本地文件系统
	appFs = afero.NewOsFs()

	// 确保目录存在
	if err := appFs.MkdirAll(cfg.TempDir, 0700); err != nil {
		return fmt.Errorf("创建临时目录失败: %w", err)
	}
	if err := appFs.MkdirAll(cfg.UploadDir, 0700); err != nil {
		return fmt.Errorf("创建上传目录失败: %w", err)
	}

	return nil
}

// GetAppFs 获取文件系统实例
func GetAppFs() afero.Fs {
	return appFs
}

// UploadFiles 上传多个文件
func UploadFiles(files []*multipart.FileHeader, userID string, modelSolve func(item *CreateParams)) ([]string, []string, error) {
	if appFs == nil || fsConfig == nil {
		return nil, nil, errors.New("附件文件系统未初始化")
	}

	var ids []string
	var filenames []string

	for _, file := range files {
		// 创建临时文件
		tempFileName := filepath.Join(fsConfig.TempDir, fmt.Sprintf("%d_%s.upload", time.Now().UnixNano(), utils.NewID()))
		tempFileName = normalizePath(tempFileName, true)

		tempFile, err := appFs.Create(tempFileName)
		if err != nil {
			return nil, nil, err
		}

		hashCode, err := SaveMultipartFile(file, tempFile)
		if err != nil {
			_ = tempFile.Close()
			_ = appFs.Remove(tempFileName)
			return nil, nil, err
		}

		_ = tempFile.Close()

		hexString := hex.EncodeToString(hashCode)
		fn := fmt.Sprintf("%s_%d", hexString, file.Size)

		targetPath := filepath.Join(fsConfig.UploadDir, fn)
		targetPath = normalizePath(targetPath, false)
		_, statErr := appFs.Stat(targetPath)
		existed := statErr == nil
		if existed {
			_ = appFs.Remove(tempFileName)
		} else if err := appFs.Rename(tempFileName, targetPath); err != nil {
			_ = appFs.Remove(tempFileName)
			return nil, nil, err
		}

		params := &CreateParams{
			ID:       utils.NewID(),
			Filename: file.Filename,
			Size:     file.Size,
			Hash:     hexString,
			UserID:   userID,
		}

		if modelSolve != nil {
			modelSolve(params)
		}

		if _, err := Create(params); err != nil {
			if !existed {
				_ = appFs.Remove(targetPath)
			}
			return nil, nil, err
		}

		filenames = append(filenames, fn)
		ids = append(ids, params.ID)
	}

	return ids, filenames, nil
}

// SaveMultipartFile 保存 multipart 文件并计算哈希
func SaveMultipartFile(fh *multipart.FileHeader, fOut afero.File) ([]byte, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()

	hash, err := blake2s.New256(nil)
	if err != nil {
		return nil, err
	}

	// 同时写入文件和计算哈希
	writer := io.MultiWriter(fOut, hash)
	if _, err := copyZeroAlloc(writer, f); err != nil {
		return nil, err
	}

	return hash.Sum(nil), nil
}

func copyZeroAlloc(w io.Writer, r io.Reader) (int64, error) {
	vbuf := copyBufPool.Get()
	buf := vbuf.([]byte)
	defer copyBufPool.Put(vbuf)
	return io.CopyBuffer(w, r, buf)
}

// GetFilePath 获取文件完整路径
func GetFilePath(baseFn string) string {
	if fsConfig == nil {
		return ""
	}
	path := filepath.Join(fsConfig.UploadDir, baseFn)
	return normalizePath(path, false)
}

// OpenFile 打开文件
func OpenFile(baseFn string) (afero.File, error) {
	if appFs == nil || fsConfig == nil {
		return nil, errors.New("附件文件系统未初始化")
	}
	return appFs.Open(GetFilePath(baseFn))
}

// GetFileInfo 获取文件信息
func GetFileInfo(baseFn string) (os.FileInfo, error) {
	if appFs == nil || fsConfig == nil {
		return nil, errors.New("附件文件系统未初始化")
	}
	return appFs.Stat(GetFilePath(baseFn))
}

// FileExists 检查文件是否存在
func FileExists(baseFn string) bool {
	info, err := GetFileInfo(baseFn)
	return err == nil && !info.IsDir()
}

// DeleteFile 删除文件
func DeleteFile(baseFn string) error {
	if appFs == nil || fsConfig == nil {
		return errors.New("附件文件系统未初始化")
	}
	return appFs.Remove(GetFilePath(baseFn))
}

// GetFileReader 获取当前用户拥有的文件，预览不存在时降级到原始文件。
func GetFileReader(userID, baseFn string) (io.Reader, int64, error) {
	storedName := strings.TrimSuffix(baseFn, "_preview")
	separator := strings.LastIndexByte(storedName, '_')
	if separator < 1 {
		return nil, 0, errors.New("无效的文件标识")
	}

	size, err := strconv.ParseInt(storedName[separator+1:], 10, 64)
	if err != nil {
		return nil, 0, errors.New("无效的文件标识")
	}
	if err := model.AttachmentGetByHashSize(userID, storedName[:separator], size); err != nil {
		return nil, 0, err
	}

	if appFs == nil || fsConfig == nil {
		return nil, 0, errors.New("附件文件系统未初始化")
	}
	file, err := OpenFile(baseFn)
	if err != nil {
		// 如果文件不存在且文件名包含 _preview 后缀，尝试降级到原始文件
		if strings.HasSuffix(baseFn, "_preview") {
			originalFn := strings.TrimSuffix(baseFn, "_preview")
			file, err = OpenFile(originalFn)
			if err != nil {
				return nil, 0, fmt.Errorf("预览文件和原始文件都不存在: %w", err)
			}
		} else {
			return nil, 0, err
		}
	}

	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, err
	}

	return file, info.Size(), nil
}

func isS3Enabled() bool {
	return fsConfig != nil && fsConfig.S3 != nil && fsConfig.S3.Enabled
}

func normalizePath(path string, trimDot bool) string {
	if isS3Enabled() {
		path = filepath.ToSlash(path)
		if trimDot {
			path = strings.TrimLeft(path, ".")
		}
	}
	return path
}
