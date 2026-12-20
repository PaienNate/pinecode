package contractimpl

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"auth/api/contract"
	"auth/internal/core/prompts"
	"auth/model"
)

func readTemplates(db *gorm.DB) (prompts.Templates, error) {
	var rows []model.PromptOverrideModel
	if err := db.Find(&rows).Error; err != nil {
		return prompts.Templates{}, err
	}
	t := prompts.Templates{Overrides: make(map[string]string, len(rows))}
	for _, r := range rows {
		t.Overrides[r.Key] = r.Source
	}
	return t, nil
}
func templateInfo(key string, o map[string]string) contract.PromptTemplateInfo {
	_, ok := o[key]
	return contract.PromptTemplateInfo{Key: key, Default: prompts.Default(key), Source: prompts.Source(key, o), Custom: ok}
}
func (d Deps) listTemplates() (any, error) {
	db, err := d.rdb()
	if err != nil {
		return nil, err
	}
	t, err := readTemplates(db)
	if err != nil {
		return nil, err
	}
	out := &contract.ConfigPromptsListResponse{}
	for _, key := range prompts.Keys {
		out.Body.Data = append(out.Body.Data, templateInfo(key, t.Overrides))
	}
	return out, nil
}

var templateAction = regexp.MustCompile(`(?s)\{\{(.*?)\}\}`)

func validateTemplate(key, src string) error {
	if strings.TrimSpace(src) == "" || len(src) > 16384 {
		return errors.New("提示词不能为空或超过 16384 字节")
	}
	for _, m := range templateAction.FindAllStringSubmatch(src, -1) {
		action := strings.TrimSpace(m[1])

		// The environment placeholders are the ones the shipped templates use.
		// This list has to grow with them: a default an operator cannot save back
		// is a settings page that rejects its own text.
		if (key == "agent" || key == "leader" || key == "staff") &&
			(action == ".CWD" || action == ".OS" || action == ".Shell" || action == ".ShellGuidance" || action == ".Language") {
			continue
		}
		if key == "leader" && (action == ".Subagents" || action == "if .Subagents" || action == "else" || action == "end") {
			continue
		}
		return fmt.Errorf("模板不支持此表达式：%s", action)
	}
	_, err := prompts.RenderSource(key, src, prompts.TemplateData{})
	return err
}
func (d Deps) saveTemplate(req *contract.ConfigPromptsSaveRequest) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	key := req.Key
	if prompts.Default(key) == "" {
		return nil, humaBadRequest("未知的提示词")
	}
	var overrides map[string]string
	if req.Body.Reset && req.Body.Source == nil {
		err = db.Where(map[string]any{"key": key}).Delete(&model.PromptOverrideModel{}).Error
	} else if !req.Body.Reset && req.Body.Source != nil {
		src := *req.Body.Source
		if e := validateTemplate(key, src); e != nil {
			return nil, humaBadRequest(e.Error())
		}
		err = db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"source"})}).Create(&model.PromptOverrideModel{Key: key, Source: src}).Error
		overrides = map[string]string{key: src}
	} else {
		return nil, humaBadRequest("请选择保存或恢复默认")
	}
	if err != nil {
		return nil, err
	}
	return &contract.ConfigPromptsSaveResponse{Body: templateInfo(key, overrides)}, nil
}
