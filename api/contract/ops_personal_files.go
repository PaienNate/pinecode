package contract

import (
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

type PersonalFileRequest struct {
	Authorization string `header:"Authorization"`
	Path          string `query:"path"`
}

type PersonalFileUploadRequest struct {
	PersonalFileRequest
	RawBody []byte `contentType:"application/octet-stream"`
}

type PersonalFileRoot struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Path  string `json:"path"`
}

type PersonalFileListResponse struct {
	Body struct {
		Path   string             `json:"path"`
		Parent string             `json:"parent"`
		Home   string             `json:"home"`
		Roots  []PersonalFileRoot `json:"roots"`
		Data   []FileSystemEntry  `json:"data"`
	}
}

type PersonalFileMkdirResponse struct{}

func RegisterPersonalFiles(api huma.API, h Handler) {
	op := func(method, name, summary string) huma.Operation {
		return huma.Operation{Method: method, Path: "/api/personal/files/" + name, OperationID: "personal.files." + name, Summary: summary, Tags: []string{"personal-files"}}
	}
	huma.Register(api, op(http.MethodGet, "list", "List personal files"), wrap[PersonalFileRequest, PersonalFileListResponse]("personal.files.list", h))
	download := op(http.MethodGet, "download", "Download a personal file")
	download.Responses = fileResponses()
	huma.Register(api, download, wrap[PersonalFileRequest, FsReadResponse]("personal.files.download", h))
	upload := op(http.MethodPost, "upload", "Upload a personal file")
	upload.MaxBodyBytes = MaxUploadBytes
	registerFileUpload(api, upload, wrap[PersonalFileUploadRequest, FsUploadResponse]("personal.files.upload", h))
	huma.Register(api, op(http.MethodPost, "mkdir", "Create a personal directory"), wrap[PersonalFileRequest, PersonalFileMkdirResponse]("personal.files.mkdir", h))
}
