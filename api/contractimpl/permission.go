package contractimpl

import (
	"encoding/json"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/agentconfig"
	"auth/internal/config"
	"auth/internal/permission"
	"auth/model"
	"auth/utils"
)

// permissions holds the calls waiting for the reader's answer.
//
// It is process wide on purpose: the turn that asks and the request that answers
// arrive on different connections, so the pending set cannot live on one of them.
var permissions = permission.New()

// permissionRequestList lists every call waiting for an answer in the requested location.
func (d Deps) permissionRequestList(in any) (any, error) {
	dir, err := d.resolve(requestedDirectory(in))
	if err != nil {
		return nil, err
	}

	pending := permissions.Pending("")
	if rdb, dbErr := d.rdb(); dbErr == nil && requestedDirectory(in) != "" && len(pending) > 0 {
		filtered := make([]permission.Request, 0, len(pending))
		for _, item := range pending {
			var row model.SessionModel
			if err := rdb.Select("directory").Where("id = ?", item.SessionID).First(&row).Error; err == nil {
				if row.Directory == dir {
					filtered = append(filtered, item)
				}
			}
		}
		pending = filtered
	}

	out := &contract.PermissionRequestListResponse{}
	out.Body.Data = permissionRequests(pending)
	out.Body.Location = contract.LocationPublicRef{Directory: contract.AbsolutePath(dir)}

	return out, nil
}

// sessionPermissionList lists one session's waiting calls.
func (d Deps) sessionPermissionList(in any) (any, error) {
	req, ok := in.(*contract.SessionPermissionListRequest)
	if !ok {
		return nil, humaBadRequest("invalid permission list request")
	}

	out := &contract.SessionPermissionListResponse{}
	out.Body.Data = permissionRequests(permissions.Pending(string(req.SessionID)))

	return out, nil
}

// permissionSavedList lists the approvals made permanent in a project.
func (d Deps) permissionSavedList(in any) (any, error) {
	req, ok := in.(*contract.PermissionSavedListRequest)
	if !ok {
		return nil, humaBadRequest("invalid saved permission request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	var rows []model.PermissionSavedModel
	query := db.Order("time_created asc")
	if projectID := strings.TrimSpace(string(req.ProjectID)); projectID != "" {
		query = query.Where("project_id = ?", projectID)
	}
	if err := query.Find(&rows).Error; err != nil {
		return nil, err
	}

	out := &contract.PermissionSavedListResponse{}
	out.Body.Data = make([]contract.PermissionSavedInfo, 0, len(rows))
	for _, row := range rows {
		out.Body.Data = append(out.Body.Data, contract.PermissionSavedInfo{
			ID:        contract.PermissionSavedID(row.ID),
			ProjectID: contract.ProjectID(row.ProjectID),
			Action:    row.Action,
			Resource:  row.Resource,
			Time: contract.PermissionSavedInfoTime{
				Created: float64(row.TimeCreated),
				Updated: float64(row.TimeCreated),
			},
		})
	}

	return out, nil
}

// sessionPermissionReply answers a waiting call.
//
// An "always" answer records the request's save patterns, not the resource it
// asked about, so approving one file approves the class the tool declared.
func (d Deps) sessionPermissionReply(in any) (any, error) {
	req, ok := in.(*contract.SessionPermissionReplyRequest)
	if !ok {
		return nil, humaBadRequest("invalid permission reply request")
	}

	decision := permission.Decision(string(req.Body.Decision))
	switch decision {
	case permission.Once, permission.Always, permission.Reject:
	default:
		return nil, humaBadRequest("unknown permission decision")
	}

	requestID := string(req.RequestID)
	waiting := permissions.Pending(string(req.SessionID))
	var target *permission.Request
	for index := range waiting {
		if waiting[index].ID == requestID {
			target = &waiting[index]
			break
		}
	}
	if target == nil {
		return nil, permissionNotFound(requestID)
	}

	if decision == permission.Always {
		if err := d.savePermission(target); err != nil {
			return nil, err
		}
	}

	if err := permissions.Reply(string(req.SessionID), requestID, decision); err != nil {
		return nil, permissionNotFound(requestID)
	}

	if decision == permission.Always {
		d.resolveMatchingPending(string(req.SessionID))
	}

	return &contract.SessionPermissionReplyResponse{}, nil
}

// resolveMatchingPending auto-approves any sibling pending requests in the same
// session that are now allowed by the updated policy (for instance after an
// "always" approval was persisted).
func (d Deps) resolveMatchingPending(sessionID string) {
	remaining := permissions.Pending(sessionID)
	if len(remaining) == 0 {
		return
	}
	db, err := d.db()
	if err != nil {
		return
	}
	var session model.SessionModel
	if err := db.Where("id = ?", sessionID).First(&session).Error; err != nil {
		return
	}
	policy := permissionSet(db, session.ProjectID, session.Permissions)
	for _, item := range remaining {
		if policy.EvaluateAll(item.Action, item.Resources) == permission.Allow {
			_ = permissions.Reply(sessionID, item.ID, permission.Once)
		}
	}
}

// savePermission records the patterns an "always" answer approves, skipping
// patterns already saved for the same project and action.
func (d Deps) savePermission(target *permission.Request) error {
	db, err := d.db()
	if err != nil {
		return err
	}

	var session model.SessionModel
	if err := db.Where("id = ?", target.SessionID).First(&session).Error; err != nil {
		return err
	}

	saved := target.Save
	if len(saved) == 0 {
		saved = []string{"*"}
	}

	seen := make(map[string]bool, len(saved))
	for _, resource := range saved {
		resource = strings.TrimSpace(resource)
		if resource == "" || seen[resource] {
			continue
		}
		seen[resource] = true
		var existing int64
		if err := db.Model(&model.PermissionSavedModel{}).
			Where("project_id = ? AND action = ? AND resource = ?", session.ProjectID, target.Action, resource).
			Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			continue
		}
		row := model.PermissionSavedModel{
			ID:          permission.NewRequestID(),
			ProjectID:   session.ProjectID,
			Action:      target.Action,
			Resource:    resource,
			TimeCreated: time.Now().UnixMilli(),
		}
		if err := db.Create(&row).Error; err != nil {
			return err
		}
	}

	return nil
}

// permissionRequests renders waiting calls for the wire.
func permissionRequests(waiting []permission.Request) []contract.PermissionRequest {
	out := make([]contract.PermissionRequest, 0, len(waiting))
	for _, item := range waiting {
		request := contract.PermissionRequest{
			ID:        contract.PermissionID(item.ID),
			SessionID: contract.SessionID(item.SessionID),
			Action:    item.Action,
			Resources: item.Resources,
		}
		if len(item.Save) > 0 {
			request.Save = item.Save
		}
		if item.Message != "" {
			message := item.Message
			request.Message = &message
		}
		if item.Metadata != nil {
			request.Metadata = jsonValues(item.Metadata)
		}
		if item.Source != nil {
			request.Source = &contract.PermissionSource{
				Type:      item.Source.Type,
				MessageID: item.Source.MessageID,
				ID:        item.Source.ID,
			}
		}
		out = append(out, request)
	}

	return out
}

// permissionSet is the policy a turn runs under: default rules, the operator's
// mode and agent.permissions ruleset, optional per-session rules, then the
// approvals the project already made.
func permissionSet(db *gorm.DB, projectID string, sessionPermissions ...string) permission.Policy {
	set := permission.Default()

	switch readExplicitPermissionMode() {
	case config.PermModeBypass:
		return permission.NewPolicy(permission.Ruleset{
			{Action: "*", Resource: "*", Effect: permission.Allow},
		}, nil)
	case config.PermModeAcceptEdits:
		set = append(set,
			permission.Rule{Action: "edit", Resource: "*", Effect: permission.Allow},
			permission.Rule{Action: "shell", Resource: "*", Effect: permission.Ask},
		)
	case config.PermModeAsk:
		set = append(set,
			permission.Rule{Action: "edit", Resource: "*", Effect: permission.Ask},
			permission.Rule{Action: "shell", Resource: "*", Effect: permission.Ask},
		)
	}

	if operatorRules := agentConfig().Ruleset(); len(operatorRules) > 0 {
		set = append(set, operatorRules...)
	}
	for _, raw := range sessionPermissions {
		if parsed := parseSessionPermissionRules(raw); len(parsed) > 0 {
			set = append(set, parsed...)
		}
	}

	if db == nil || strings.TrimSpace(projectID) == "" {
		return permission.NewPolicy(set, nil)
	}

	var rows []model.PermissionSavedModel
	if err := db.Where("project_id = ?", projectID).Order("time_created asc").Find(&rows).Error; err != nil {
		return permission.NewPolicy(set, nil)
	}

	saved := make(permission.Ruleset, 0, len(rows))
	for _, row := range rows {
		saved = append(saved, permission.Rule{Action: row.Action, Resource: row.Resource, Effect: permission.Allow})
	}

	return permission.NewPolicy(set, saved)
}

func parseSessionPermissionRules(raw string) permission.Ruleset {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var rules []struct {
		Action   string `json:"action"`
		Resource string `json:"resource"`
		Effect   string `json:"effect"`
	}
	if err := json.Unmarshal([]byte(raw), &rules); err != nil {
		return nil
	}
	out := make(permission.Ruleset, 0, len(rules))
	for _, r := range rules {
		action := strings.TrimSpace(r.Action)
		resource := strings.TrimSpace(r.Resource)
		if action == "" {
			continue
		}
		if resource == "" {
			resource = "*"
		}
		switch strings.ToLower(strings.TrimSpace(r.Effect)) {
		case "allow":
			out = append(out, permission.Rule{Action: action, Resource: resource, Effect: permission.Allow})
		case "deny":
			out = append(out, permission.Rule{Action: action, Resource: resource, Effect: permission.Deny})
		case "ask":
			out = append(out, permission.Rule{Action: action, Resource: resource, Effect: permission.Ask})
		}
	}
	return out
}

// readExplicitPermissionMode returns an explicitly configured permission mode
// (via env, config.yaml, or permission-mode.json), or "" when none is set.
func readExplicitPermissionMode() string {
	// A deployment may pin the mode; PINECODE_PERMISSION_MODE wins over the
	// operator's saved choice because it is set where the process starts.
	if mode := strings.ToLower(strings.TrimSpace(os.Getenv("PINECODE_PERMISSION_MODE"))); config.IsPermissionMode(mode) {
		return mode
	}

	// The agent section is the authority now. The separate permission-mode.json
	// is still read so an install that predates it keeps the choice it made.
	agent := utils.Current().Agent
	if strings.TrimSpace(agent.Experimental.PermissionMode) != "" {
		return agent.PermissionMode()
	}
	if mode := config.ReadDefaultPermissionMode(agentconfig.Home()); mode != "" {
		return mode
	}

	return ""
}

// readPermissionMode returns the mode the operator chose last, or ask.
func readPermissionMode() string {
	if mode := readExplicitPermissionMode(); mode != "" {
		return mode
	}
	return config.PermModeAsk
}

// unattendedTurn reports whether nobody is watching this turn, in which case a
// call that would ask is refused instead of waiting for an answer that cannot
// come.
func unattendedTurn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PINECODE_UNATTENDED"))) {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	}

	if u := utils.Current().Agent.Experimental.Unattended; u != nil {
		return *u
	}
	return false
}
