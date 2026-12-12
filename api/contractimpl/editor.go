package contractimpl

import (
	"strings"

	"auth/api/contract"
	"auth/internal/host/desktop"
)

func (d Deps) configEditors() (any, error) {
	detected := desktop.DetectEditors()
	out := make([]contract.ConfigEditorOption, 0, len(detected))
	for _, ed := range detected {
		out = append(out, contract.ConfigEditorOption{
			ID:   ed.ID,
			Name: ed.Name,
			Path: ed.Path,
		})
	}
	return &contract.ConfigEditorsResponse{Body: out}, nil
}

func (d Deps) locationOpenEditor(req *contract.LocationOpenEditorRequest) (any, error) {
	target := strings.TrimSpace(req.Body.Path)
	if target == "" {
		return nil, humaBadRequest("path is required")
	}
	resolved, err := d.resolve(target)
	if err != nil {
		return nil, err
	}
	if err := desktop.OpenInEditor(req.Body.Editor, req.Body.CustomCommand, resolved); err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.LocationOpenEditorResponse{
		Body: contract.LocationOpenEditorResponseBody{Opened: true},
	}, nil
}
