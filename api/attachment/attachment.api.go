package attachment

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"auth/api/h"
	"auth/model"
	"auth/service/attachment"
	"auth/utils"
)

// Register 注册附件路由
func Register(api huma.API, cfg *utils.AppConfig) {
	group := huma.NewGroup(api, "/api/v1/attachments")
	group.UseMiddleware(h.HumaUserMiddleware)

	// 上传接口
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodPost,
		OperationID: "attachments-upload",
		Path:        "/upload",
		Summary:     "上传附件",
		Description: "上传附件文件，返回附件ID和存储文件名",
		Tags:        []string{"attachments-附件"},
	}, attachmentUploadHandler)

	// 上传临时附件（显式标记）
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodPost,
		OperationID: "attachments-upload-temp",
		Path:        "/attachments-upload",
		Summary:     "上传临时附件",
		Description: "上传临时附件，后续需要确认才能成为正式附件",
		Tags:        []string{"attachments-附件"},
	}, attachmentUploadTempHandler)

	// 当前用户附件列表
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodGet,
		OperationID: "attachments-list-self",
		Path:        "/list",
		Summary:     "我的附件列表",
		Description: "获取当前登录用户上传的附件列表",
		Tags:        []string{"attachments-附件"},
	}, attachmentListHandler)

	// 获取附件详情
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodGet,
		OperationID: "attachments-get",
		Path:        "/attachment/get/{id}",
		Summary:     "获取附件详情",
		Description: "根据附件ID查询详细信息",
		Tags:        []string{"attachments-附件"},
	}, attachmentGetHandler)

	// 按 RootID 获取附件
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodGet,
		OperationID: "attachments-list-by-root",
		Path:        "/attachments-list",
		Summary:     "按RootID获取附件",
		Description: "根据根对象ID查询附件列表",
		Tags:        []string{"attachments-附件"},
	}, attachmentListByRootHandler)

	// 按 ParentID 获取附件
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodGet,
		OperationID: "attachments-list-by-parent",
		Path:        "/attachment-list-by-parent",
		Summary:     "按ParentID获取附件",
		Description: "根据父对象ID查询附件列表",
		Tags:        []string{"attachments-附件"},
	}, attachmentListByParentHandler)

	// 按ID列表批量获取附件
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodPost,
		OperationID: "attachments-list-by-ids",
		Path:        "/attachments-list-by-ids",
		Summary:     "按ID列表获取附件",
		Description: "批量查询附件信息",
		Tags:        []string{"attachments-附件"},
	}, attachmentListByIDsHandler)

	// 确认附件（将临时附件转为正式附件）
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodPost,
		OperationID: "attachments-confirm",
		Path:        "/attachments-confirm",
		Summary:     "确认附件",
		Description: "将临时附件转为正式附件，并可更新关联信息",
		Tags:        []string{"attachments-附件"},
	}, attachmentConfirmHandler)

	// 设置备注
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodPost,
		OperationID: "attachments-set-note",
		Path:        "/attachments-set-note",
		Summary:     "设置备注",
		Description: "批量设置附件备注",
		Tags:        []string{"attachments-附件"},
	}, attachmentSetNoteHandler)

	// 设置备注2
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodPost,
		OperationID: "attachments-set-note2",
		Path:        "/attachments-set-note2",
		Summary:     "设置备注2",
		Description: "批量设置附件备注2（用于分类等）",
		Tags:        []string{"attachments-附件"},
	}, attachmentSetNote2Handler)

	// 设置扩展信息
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodPost,
		OperationID: "attachments-set-extra",
		Path:        "/attachments-set-extra",
		Summary:     "设置扩展信息",
		Description: "批量设置附件扩展信息",
		Tags:        []string{"attachments-附件"},
	}, attachmentSetExtraHandler)

	// 删除附件
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodPost,
		OperationID: "attachments-delete",
		Path:        "/attachments-delete",
		Summary:     "删除附件",
		Description: "批量删除附件（软删除）",
		Tags:        []string{"attachments-附件"},
	}, attachmentDeleteHandler)

	// 下载附件
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodGet,
		OperationID: "attachments-download",
		Path:        "/file/{baseFn}/{fn}",
		Summary:     "下载附件",
		Description: "根据文件标识下载附件",
		Tags:        []string{"attachments-附件"},
	}, attachmentDownloadHandler)

	// 通过ID下载附件
	h.HumaRegister(group, huma.Operation{
		Method:      http.MethodGet,
		OperationID: "attachments-download-by-id",
		Path:        "/download/{id}",
		Summary:     "通过ID下载附件",
		Description: "根据附件ID下载附件文件",
		Tags:        []string{"attachments-附件"},
	}, attachmentDownloadByIdHandler)
}

// ============ 上传 ============

type attachmentUploadInput struct {
	RawBody huma.MultipartFormFiles[struct{}]
}

// AttachmentUploadResponse 上传附件的响应结构
type AttachmentUploadResponse struct {
	Status int `json:"-"`
	Body   struct {
		Message string   `json:"message" doc:"提示信息"`
		Files   []string `json:"files" doc:"文件保存名列表"`
		Ids     []string `json:"ids" doc:"附件ID列表"`
	} `json:"body"`
}

func attachmentUploadHandler(ctx context.Context, input *attachmentUploadInput) (*AttachmentUploadResponse, error) {
	return handleAttachmentUpload(ctx, input.RawBody.Form, false)
}

func attachmentUploadTempHandler(ctx context.Context, input *attachmentUploadInput) (*AttachmentUploadResponse, error) {
	return handleAttachmentUpload(ctx, input.RawBody.Form, true)
}

func handleAttachmentUpload(ctx context.Context, form *multipart.Form, isTemp bool) (*AttachmentUploadResponse, error) {
	if form == nil {
		return nil, huma.NewError(http.StatusBadRequest, "解析上传表单失败")
	}

	files := form.File["file"]
	if len(files) == 0 {
		return nil, huma.NewError(http.StatusBadRequest, "未找到上传文件")
	}

	user := h.GetUserInfo(ctx)
	if user == nil {
		return nil, huma.NewError(http.StatusUnauthorized, "用户未认证")
	}

	// 解析表单字段
	parentID := getFormValue(form, "parentId")
	parentIDType := getFormValue(form, "parentIdType")
	rootID := getFormValue(form, "rootId")
	rootIDType := getFormValue(form, "rootIdType")
	extra := getFormValue(form, "extra")

	uploadErr, ids, filenames := attachment.UploadFiles(files, user.ID, func(item *attachment.CreateParams) {
		item.ParentID = parentID
		item.ParentIDType = parentIDType
		item.RootID = rootID
		item.RootIDType = rootIDType
		item.Extra = extra
		if isTemp {
			item.IsTemp = true
		}
	})

	if uploadErr != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "上传附件失败", uploadErr)
	}

	resp := &AttachmentUploadResponse{}
	resp.Status = http.StatusOK
	resp.Body.Message = "上传成功"
	resp.Body.Files = filenames
	resp.Body.Ids = ids
	return resp, nil
}

// ============ 获取详情 ============

type attachmentGetInput struct {
	ID string `path:"id" doc:"附件ID"`
}

func attachmentGetHandler(ctx context.Context, input *attachmentGetInput) (*h.ItemResponse[*model.Attachment], error) {
	if input.ID == "" {
		return nil, huma.NewError(http.StatusBadRequest, "附件ID不能为空")
	}

	att, err := attachment.GetByID(h.GetUserInfo(ctx).ID, input.ID)
	if err != nil {
		return nil, huma.NewError(http.StatusNotFound, "附件不存在", err)
	}

	resp := h.NewItemResponse(att)
	resp.Status = http.StatusOK
	return resp, nil
}

// ============ 列表查询 ============

type attachmentListInput struct {
	Page int `query:"page" default:"1" doc:"页码"`
	Size int `query:"size" default:"20" doc:"每页数量"`
}

type attachmentListOutput struct {
	Status int `json:"-"`
	Body   struct {
		Items []*model.Attachment `json:"items" doc:"附件列表"`
		Total int64               `json:"total" doc:"总数"`
		Page  int                 `json:"page" doc:"当前页"`
		Size  int                 `json:"size" doc:"每页数量"`
	} `json:"body"`
}

func attachmentListHandler(ctx context.Context, input *attachmentListInput) (*attachmentListOutput, error) {
	user := h.GetUserInfo(ctx)
	if user == nil {
		return nil, huma.NewError(http.StatusUnauthorized, "用户未认证")
	}

	result, err := attachment.ListByUserID(user.ID, input.Page, input.Size)
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "查询失败", err)
	}

	output := &attachmentListOutput{}
	output.Status = http.StatusOK
	output.Body.Items = result.Items
	output.Body.Total = result.Total
	output.Body.Page = result.Page
	output.Body.Size = result.Size
	return output, nil
}

// ============ 按 RootID 查询 ============

type attachmentListByRootInput struct {
	RootID     string `query:"rootId" doc:"根对象ID"`
	RootIDType string `query:"rootIdType" doc:"根对象类型"`
	Note       string `query:"note" doc:"备注信息"`
	Note2      string `query:"note2" doc:"备注信息"`
}

func attachmentListByRootHandler(ctx context.Context, input *attachmentListByRootInput) (*h.ItemsResponse[*model.Attachment], error) {
	if input.RootID == "" {
		return nil, huma.NewError(http.StatusBadRequest, "rootId不能为空")
	}

	items, err := attachment.ListByRootIDEx(h.GetUserInfo(ctx).ID, input.RootIDType, input.RootID, input.Note, input.Note2)
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "查询附件列表失败", err)
	}

	resp := h.NewItemsResponse(items)
	resp.Status = http.StatusOK
	return resp, nil
}

// ============ 按 ParentID 查询 ============

type attachmentListByParentInput struct {
	ParentID     string `query:"parentId" doc:"父对象ID"`
	ParentIDType string `query:"parentIdType" doc:"父对象类型"`
	Note         string `query:"note" doc:"备注信息"`
	Note2        string `query:"note2" doc:"备注信息"`
}

func attachmentListByParentHandler(ctx context.Context, input *attachmentListByParentInput) (*h.ItemsResponse[*model.Attachment], error) {
	if input.ParentID == "" {
		return nil, huma.NewError(http.StatusBadRequest, "parentId不能为空")
	}

	items, err := attachment.ListByParentIDEx(h.GetUserInfo(ctx).ID, input.ParentIDType, input.ParentID, input.Note, input.Note2)
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "查询附件列表失败", err)
	}

	resp := h.NewItemsResponse(items)
	resp.Status = http.StatusOK
	return resp, nil
}

// ============ 按 IDs 查询 ============

type attachmentListByIDsInput struct {
	Body struct {
		IDs []string `json:"ids" doc:"附件ID列表"`
	}
}

func attachmentListByIDsHandler(ctx context.Context, input *attachmentListByIDsInput) (*h.ItemsResponse[*model.Attachment], error) {
	if len(input.Body.IDs) == 0 {
		return nil, huma.NewError(http.StatusBadRequest, "ids不能为空")
	}

	items, err := attachment.ListByIDs(h.GetUserInfo(ctx).ID, input.Body.IDs)
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "查询附件列表失败", err)
	}

	resp := h.NewItemsResponse(items)
	resp.Status = http.StatusOK
	return resp, nil
}

// ============ 确认附件 ============

type attachmentConfirmInput struct {
	Body AttachmentSetConfirmRequest
}

type AttachmentSetConfirmRequest struct {
	IDs          []string `json:"ids" doc:"附件ID列表"`
	RootIDType   string   `json:"rootIdType,omitempty" doc:"根对象类型"`
	RootID       string   `json:"rootId,omitempty" doc:"根对象ID"`
	ParentIDType string   `json:"parentIdType,omitempty" doc:"父对象类型"`
	ParentID     string   `json:"parentId,omitempty" doc:"父对象ID"`
	Extra        *string  `json:"extra,omitempty" doc:"扩展信息"`
	Note         *string  `json:"note,omitempty" doc:"备注"`
	Note2        *string  `json:"note2,omitempty" doc:"备注2"`
	IsTemp       *bool    `json:"isTemp,omitempty" doc:"是否临时文件"`
}

func attachmentConfirmHandler(ctx context.Context, input *attachmentConfirmInput) (*h.MessageResponse, error) {
	req := input.Body
	if len(req.IDs) == 0 {
		return nil, huma.NewError(http.StatusBadRequest, "ids不能为空")
	}

	params := &attachment.ConfirmParams{
		RootID:       req.RootID,
		RootIDType:   req.RootIDType,
		ParentID:     req.ParentID,
		ParentIDType: req.ParentIDType,
		Extra:        req.Extra,
		Note:         req.Note,
		Note2:        req.Note2,
		IsTemp:       req.IsTemp,
	}

	if err := attachment.SetConfirm(h.GetUserInfo(ctx).ID, req.IDs, params); err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "确认附件失败", err)
	}

	return h.NewMessageResponse("处理成功"), nil
}

// ============ 设置备注 ============

type attachmentSetNoteInput struct {
	Body struct {
		IDs  []string `json:"ids" doc:"附件ID列表"`
		Note string   `json:"note" doc:"备注内容"`
	}
}

func attachmentSetNoteHandler(ctx context.Context, input *attachmentSetNoteInput) (*h.MessageResponse, error) {
	if len(input.Body.IDs) == 0 {
		return nil, huma.NewError(http.StatusBadRequest, "ids不能为空")
	}
	if err := attachment.SetNote(h.GetUserInfo(ctx).ID, input.Body.IDs, input.Body.Note); err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "设置备注失败", err)
	}
	return h.NewMessageResponse("处理成功"), nil
}

// ============ 设置备注2 ============

type attachmentSetNote2Input struct {
	Body struct {
		IDs   []string `json:"ids" doc:"附件ID列表"`
		Note2 string   `json:"note2" doc:"备注2内容"`
	}
}

func attachmentSetNote2Handler(ctx context.Context, input *attachmentSetNote2Input) (*h.MessageResponse, error) {
	if len(input.Body.IDs) == 0 {
		return nil, huma.NewError(http.StatusBadRequest, "ids不能为空")
	}
	if err := attachment.SetNote2(h.GetUserInfo(ctx).ID, input.Body.IDs, input.Body.Note2); err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "设置备注2失败", err)
	}
	return h.NewMessageResponse("处理成功"), nil
}

// ============ 设置扩展信息 ============

type attachmentSetExtraInput struct {
	Body struct {
		IDs   []string `json:"ids" doc:"附件ID列表"`
		Extra string   `json:"extra" doc:"扩展信息"`
	}
}

func attachmentSetExtraHandler(ctx context.Context, input *attachmentSetExtraInput) (*h.MessageResponse, error) {
	if len(input.Body.IDs) == 0 {
		return nil, huma.NewError(http.StatusBadRequest, "ids不能为空")
	}
	if err := attachment.SetExtra(h.GetUserInfo(ctx).ID, input.Body.IDs, input.Body.Extra); err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "设置扩展信息失败", err)
	}
	return h.NewMessageResponse("处理成功"), nil
}

// ============ 删除 ============

type attachmentDeleteInput struct {
	Body struct {
		IDs []string `json:"ids" doc:"附件ID列表"`
	}
}

func attachmentDeleteHandler(ctx context.Context, input *attachmentDeleteInput) (*struct {
	Status int `json:"-"`
	Body   struct {
		RowsAffected int64 `json:"rowsAffected" doc:"受影响的记录数"`
	} `json:"body"`
}, error) {
	if len(input.Body.IDs) == 0 {
		return nil, huma.NewError(http.StatusBadRequest, "ids不能为空")
	}

	affected, err := attachment.DeleteByIDs(h.GetUserInfo(ctx).ID, input.Body.IDs)
	if err != nil {
		return nil, huma.NewError(http.StatusInternalServerError, "删除附件失败", err)
	}

	resp := &struct {
		Status int `json:"-"`
		Body   struct {
			RowsAffected int64 `json:"rowsAffected" doc:"受影响的记录数"`
		} `json:"body"`
	}{}
	resp.Status = http.StatusOK
	resp.Body.RowsAffected = affected
	return resp, nil
}

// ============ 下载 ============

type attachmentDownloadInput struct {
	BaseFn string `path:"baseFn" doc:"存储使用的基础文件名"`
	Fn     string `path:"fn" doc:"原始文件名"`
}

func attachmentDownloadHandler(ctx context.Context, input *attachmentDownloadInput) (*huma.StreamResponse, error) {
	if input.BaseFn == "" {
		return nil, huma.NewError(http.StatusBadRequest, "文件标识不能为空")
	}

	reader, size, err := attachment.GetFileReader(h.GetUserInfo(ctx).ID, input.BaseFn)
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, "文件读取失败", err)
	}

	return &huma.StreamResponse{
		Body: func(hctx huma.Context) {
			setDownloadHeaders(hctx, input.Fn, size)

			writer := hctx.BodyWriter()
			if rc, ok := reader.(io.ReadCloser); ok {
				defer rc.Close()
				if _, copyErr := io.Copy(writer, rc); copyErr != nil {
					hctx.SetStatus(http.StatusInternalServerError)
				}
				return
			}

			if _, copyErr := io.Copy(writer, reader); copyErr != nil {
				hctx.SetStatus(http.StatusInternalServerError)
			}
		},
	}, nil
}

// ============ 通过ID下载 ============

type attachmentDownloadByIdInput struct {
	ID string `path:"id" doc:"附件ID"`
}

func attachmentDownloadByIdHandler(ctx context.Context, input *attachmentDownloadByIdInput) (*huma.StreamResponse, error) {
	if input.ID == "" {
		return nil, huma.NewError(http.StatusBadRequest, "附件ID不能为空")
	}

	userID := h.GetUserInfo(ctx).ID
	att, err := attachment.GetByID(userID, input.ID)
	if err != nil {
		return nil, huma.NewError(http.StatusNotFound, "附件不存在", err)
	}

	baseFn := att.GetRealFilename()
	reader, size, err := attachment.GetFileReader(userID, baseFn)
	if err != nil {
		return nil, huma.NewError(http.StatusBadRequest, "文件读取失败", err)
	}

	return &huma.StreamResponse{
		Body: func(hctx huma.Context) {
			setDownloadHeaders(hctx, att.Filename, size)

			writer := hctx.BodyWriter()
			if rc, ok := reader.(io.ReadCloser); ok {
				defer rc.Close()
				if _, copyErr := io.Copy(writer, rc); copyErr != nil {
					hctx.SetStatus(http.StatusInternalServerError)
				}
				return
			}

			if _, copyErr := io.Copy(writer, reader); copyErr != nil {
				hctx.SetStatus(http.StatusInternalServerError)
			}
		},
	}, nil
}

func setDownloadHeaders(hctx huma.Context, fn string, size int64) {
	contentType := getContentTypeByExtension(fn)
	hctx.SetHeader("Content-Type", contentType)
	hctx.SetHeader("X-Content-Type-Options", "nosniff")
	if size > 0 {
		hctx.SetHeader("Content-Length", strconv.FormatInt(size, 10))
	}
	if contentType == "application/octet-stream" {
		disposition := "attachment"
		if fn != "" {
			if formatted := mime.FormatMediaType("attachment", map[string]string{"filename": fn}); formatted != "" {
				disposition = formatted
			}
		}
		hctx.SetHeader("Content-Disposition", disposition)
	}
}

// ============ 工具函数 ============

func getFormValue(form *multipart.Form, key string) string {
	if values, ok := form.Value[key]; ok && len(values) > 0 {
		return values[0]
	}
	return ""
}
