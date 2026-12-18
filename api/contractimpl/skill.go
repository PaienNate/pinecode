package contractimpl

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/PaienNate/pineagent/skills"

	"auth/api/contract"
	bundledskills "auth/internal/workspace/skills"
	"auth/utils"
)

// skillCatalogItems is every skill this workspace has, disabled ones included.
//
// The settings page has to show a skill that is switched off, otherwise there is
// no way to switch it back on, so this is the unfiltered list: availability is
// the enabled flag rather than the absence of a row.
func (d Deps) skillCatalogItems(dir string) ([]skills.Skill, map[string]struct{}) {
	agent := utils.Current().Agent
	all := skills.Merge(bundledskills.Bundled(), skills.LoadScoped(skillRoots(dir)))

	return all, skills.ReadDisabled(agent.DisabledSkillsFile())
}

// skillList answers with every skill the workspace can see.
func (d Deps) skillList(in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	all, disabled := d.skillCatalogItems(dir)
	sort.SliceStable(all, func(i, j int) bool { return all[i].Name < all[j].Name })

	data := make([]contract.SkillInfo, 0, len(all))
	for _, skill := range all {
		// The list leaves the body out: ten skills of instructions would be read
		// on every page load, and only the one the reader opens is wanted.
		data = append(data, skillInfo(skill, disabled, false))
	}

	out := &contract.SkillListResponse{}
	out.Body = contract.SkillListResponseBody{
		Data:     data,
		Location: contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)},
	}

	return out, nil
}

// skillInfo projects a loaded skill onto the wire, keeping its body out unless
// asked for.
func skillInfo(skill skills.Skill, disabled map[string]struct{}, withBody bool) contract.SkillInfo {
	_, off := disabled[skill.Name]

	info := contract.SkillInfo{
		Enabled: !off,
		ID:      contract.SkillID(skill.Name),
		Name:    contract.SkillName(skill.Name),
		Path:    contract.AbsolutePath(skill.Path),
		Scope:   skill.Scope,
	}
	if withBody {
		info.Content = skill.Content
	}
	if skill.Description != "" {
		description := skill.Description
		info.Description = &description
	}

	return info
}

// skillGet answers with one skill, its body included, which is what the reader
// sees when they open it.
func (d Deps) skillGet(in any) (any, error) {
	name, found := requestedString(in, "Name")
	if !found || name == "" {
		return nil, humaBadRequest("skill name is required")
	}

	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	all, disabled := d.skillCatalogItems(dir)
	for _, skill := range all {
		if skill.Name != name {
			continue
		}

		out := &contract.SkillGetResponse{}
		out.Body = contract.SkillGetResponseBody{Data: skillInfo(skill, disabled, true)}

		return out, nil
	}

	return nil, humaNotFound("no such skill: " + name)
}

// skillEnable switches a skill back on.
func (d Deps) skillEnable(in any) (any, error) {
	return d.setSkillEnabled(in, true)
}

// skillDisable switches a skill off, so a turn no longer pulls it in.
func (d Deps) skillDisable(in any) (any, error) {
	return d.setSkillEnabled(in, false)
}

// setSkillEnabled writes the switch and tells the clients, which reload the list
// they show rather than guessing at the new state.
func (d Deps) setSkillEnabled(in any, enabled bool) (any, error) {
	name, found := requestedString(in, "Name")
	if !found || name == "" {
		return nil, humaBadRequest("skill name is required")
	}

	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	// A name nothing answers to would be written into the list and never take
	// effect, so it is a miss rather than a silent success.
	all, _ := d.skillCatalogItems(dir)
	known := false
	for _, skill := range all {
		if skill.Name == name {
			known = true
			break
		}
	}
	if !known {
		return nil, humaNotFound("no such skill: " + name)
	}

	file := utils.Current().Agent.DisabledSkillsFile()
	if enabled {
		err = skills.EnableSkill(file, name)
	} else {
		err = skills.DisableSkill(file, name)
	}
	if err != nil {
		return nil, err
	}

	contract.PublishTypedEvent("skill.updated", map[string]any{
		"name":    name,
		"enabled": enabled,
	})
	contract.PublishTypedEvent("command.updated", map[string]any{})

	if enabled {
		return &contract.SkillEnableResponse{}, nil
	}

	return &contract.SkillDisableResponse{}, nil
}

// skillFile answers GET /api/experimental/skill/{skillID}/file/*path, mirroring
// OpenCode's SkillHandler (`packages/server/src/handlers/skill.ts`).
func (d Deps) skillFile(req *contract.ExperimentalSkillFileRequest) (any, error) {
	skillID := strings.TrimSpace(string(req.SkillID))
	if skillID == "" {
		return nil, humaBadRequest("skill id is required")
	}

	dir, err := d.resolve(req.LocationDirectory)
	if err != nil {
		return nil, err
	}

	all, _ := d.skillCatalogItems(dir)
	var found *skills.Skill
	for i := range all {
		if all[i].Name == skillID {
			found = &all[i]
			break
		}
	}
	if found == nil {
		return nil, humaNotFound("no such skill: " + skillID)
	}

	rel := strings.TrimPrefix(strings.TrimSpace(req.Path), "/")
	if rel == "" {
		rel = filepath.Base(found.Path)
	}
	cleanRel := filepath.Clean(rel)
	if filepath.IsAbs(cleanRel) || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return nil, humaBadRequest("invalid skill file path")
	}

	if found.Scope == "bundled" || !filepath.IsAbs(found.Path) {
		data, err := bundledskills.ReadBundledFile(found.Path, cleanRel)
		if err != nil {
			if cleanRel == "SKILL.md" || cleanRel == filepath.Base(found.Path) {
				data = []byte(found.Content)
			} else {
				return nil, fsError(cleanRel, os.ErrNotExist)
			}
		}
		contentType := mime.TypeByExtension(filepath.Ext(cleanRel))
		if contentType == "" {
			if strings.EqualFold(filepath.Ext(cleanRel), ".md") {
				contentType = "text/markdown; charset=utf-8"
			} else {
				contentType = http.DetectContentType(data)
			}
		}
		return &contract.ExperimentalSkillFileResponse{
			Body: func(ctx huma.Context) {
				ctx.SetHeader("Content-Type", contentType)
				ctx.SetStatus(http.StatusOK)
				_, _ = ctx.BodyWriter().Write(data)
			},
		}, nil
	}

	root := filepath.Dir(found.Path)
	if resolvedRoot, err := filepath.EvalSymlinks(root); err == nil {
		root = resolvedRoot
	}
	target := filepath.Join(root, cleanRel)
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, fsError(cleanRel, os.ErrNotExist)
	}
	if !pathWithin(root, resolvedTarget) {
		return nil, humaBadRequest("file escapes skill directory")
	}
	info, err := os.Stat(resolvedTarget)
	if err != nil || info.IsDir() {
		return nil, fsError(cleanRel, os.ErrNotExist)
	}
	data, err := os.ReadFile(resolvedTarget)
	if err != nil {
		return nil, fsError(cleanRel, os.ErrNotExist)
	}

	contentType := mime.TypeByExtension(filepath.Ext(resolvedTarget))
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	return &contract.ExperimentalSkillFileResponse{
		Body: func(ctx huma.Context) {
			ctx.SetHeader("Content-Type", contentType)
			ctx.SetStatus(http.StatusOK)
			_, _ = ctx.BodyWriter().Write(data)
		},
	}, nil
}
