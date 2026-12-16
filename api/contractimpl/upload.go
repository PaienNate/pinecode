package contractimpl

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"os"
	"path/filepath"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/contract"
)

func (d Deps) fileUpload(ctx context.Context, in *contract.FsUploadRequest) (any, error) {
	dir, err := d.resolve(in.LocationDirectory)
	if err != nil {
		return nil, err
	}
	root, err := d.fileRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	path, err := uploadNewFile(ctx, root, in.Path, in.RawBody)
	if err != nil {
		return nil, err
	}
	contract.PublishLocatedEvent("filesystem.changed", dir, map[string]any{
		"file":  filepath.Join(dir, path),
		"event": "add",
	})
	return &contract.FsUploadResponse{Body: contract.FsUploadResult{Path: filepath.ToSlash(path)}}, nil
}

func uploadNewFile(ctx context.Context, root *os.Root, path string, data []byte) (string, error) {
	if !filepath.IsLocal(path) || filepath.Clean(path) == "." || filepath.Base(path) == ".." || filepath.Base(path) == "." {
		return "", humaBadRequest("invalid upload path")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path = filepath.Clean(path)
	parent, err := root.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", fsError(path, err)
	}
	defer parent.Close()
	temp := ".pine-upload-" + rand.Text()
	file, err := parent.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", fsError(path, err)
	}
	defer func() {
		if err := parent.Remove(temp); err != nil {
			log.Printf("clean up temporary upload: %v", err)
		}
	}()
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return "", fsError(path, err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Link publishes the completed file and fails atomically if the target exists.
	if err := parent.Link(temp, filepath.Base(path)); err != nil {
		if errors.Is(err, os.ErrExist) {
			return "", huma.Error409Conflict("a file with this name already exists")
		}
		return "", fsError(path, err)
	}
	return path, nil
}
