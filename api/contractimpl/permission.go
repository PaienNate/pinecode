package contractimpl

import (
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

// permissionRequestList lists every call waiting for an answer.
func (d Deps) permissionRequestList(in any) (any, error) {
	_, _ = in.(*contract.PermissionRequestListRequest)

	out := &contract.PermissionRequestListResponse{}
	out.Body.Data = permissionRequests(permissions.Pending(""))
	out.Body.Location = contract.LocationPublicRef{Directory: contract.AbsolutePath(d.Directory)}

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
		return nil, humaNotFound("permission request not found")
	}

	if err := permissions.Reply(string(req.SessionID), requestID, decision); err != nil {
		return nil, humaNotFound("permission request not found")
	}

	if decision == permission.Always {
		if err := d.savePermission(target); err != nil {
			return nil, err
		}
	}

	return &contract.SessionPermissionReplyResponse{}, nil
}

// savePermission records the patterns an "always" answer approves.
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

	for _, resource := range saved {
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

// permissionSet is the policy a turn runs under: the operator's mode, then the
// approvals the project already made.
func permissionSet(db *gorm.DB, projectID string) permission.Policy {
	set := permission.Default()

	switch readPermissionMode() {
	case config.PermModeBypass:
		return permission.NewPolicy(permission.Ruleset{
			{Action: "*", Resource: "*", Effect: permission.Allow},
		}, nil)
	case config.PermModeAcceptEdits:
		set = append(set, permission.Rule{Action: "edit", Resource: "*", Effect: permission.Allow})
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

// readPermissionMode returns the mode the operator chose last, or ask.
func readPermissionMode() string {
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

	return config.PermModeAsk
}

// unattendedTurn reports whether nobody is watching this turn, in which case a
// call that would ask is refused instead of waiting for an answer that cannot
// come.
func unattendedTurn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PINECODE_UNATTENDED"))) {
	case "1", "true", "yes":
		return true
	}

	return false
}
