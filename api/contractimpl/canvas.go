package contractimpl

import (
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"

	"auth/api/contract"
	"auth/internal/workspace/canvas"
	"auth/service/session"
)

var canvasLeases = canvas.NewLeases()
var canvasHost = regexp.MustCompile(`^[a-zA-Z0-9.:\[\]-]+$`)

func (d Deps) canvasDirectory(id string) (string, error) {
	db, err := d.rdb()
	if err != nil {
		return "", err
	}
	row, err := session.Get(db, id)
	if errors.Is(err, session.ErrNotFound) {
		return "", sessionNotFound(id)
	}
	if err != nil {
		return "", err
	}
	root, err := d.fileRoot(row.Directory)
	if err != nil {
		return "", err
	}
	root.Close()
	return row.Directory, nil
}

func (d Deps) canvasShow(in *contract.CanvasShowRequest) (any, error) {
	dir, err := d.canvasDirectory(in.SessionID)
	if err != nil {
		return nil, err
	}
	ref, err := canvas.Show(dir, canvas.ShowRequest{Path: in.Body.Path, File: in.Body.File, Device: in.Body.Device})
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	return &contract.CanvasShowResponse{Body: contract.CanvasReference{File: ref.File, Frame: ref.Frame}}, nil
}

func (d Deps) canvasFrame(in *contract.CanvasFrameRequest) (any, error) {
	dir, err := d.canvasDirectory(in.SessionID)
	if err != nil {
		return nil, err
	}
	frame, err := canvas.Lookup(dir, in.Body.File, in.Body.Frame)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	stamp := canvas.Stamp(dir, frame.Root)
	token := canvasLeases.Open(in.Body.Token, canvas.Claim{Session: in.SessionID, File: in.Body.File, Frame: in.Body.Frame, Workspace: dir, Root: frame.Root, Page: frame.Page, Stamp: stamp}, time.Now())
	out := &contract.CanvasFrameResponse{}
	out.Body.URL = "/api/canvas/frame/" + token + "/" + url.PathEscape(path.Base(frame.Page))
	out.Body.Stamp = stamp
	return out, nil
}

func (d Deps) canvasClaim(token string) (canvas.Claim, canvas.Frame, error) {
	claim, ok := canvasLeases.Get(token, time.Now())
	if !ok {
		return canvas.Claim{}, canvas.Frame{}, huma.Error404NotFound("invalid canvas frame")
	}
	dir, err := d.canvasDirectory(claim.Session)
	if err != nil || dir != claim.Workspace {
		return canvas.Claim{}, canvas.Frame{}, huma.Error404NotFound("invalid canvas workspace")
	}
	frame, err := canvas.Lookup(dir, claim.File, claim.Frame)
	if err != nil || frame.Root != claim.Root || frame.Page != claim.Page {
		return canvas.Claim{}, canvas.Frame{}, huma.Error404NotFound("canvas frame changed")
	}
	return claim, frame, nil
}

func (d Deps) canvasResource(in *contract.CanvasResourceRequest) (any, error) {
	_, frame, err := d.canvasClaim(in.Token)
	if err != nil {
		return nil, err
	}
	return &contract.FsReadResponse{Body: func(ctx huma.Context) {
		g := humagin.Unwrap(ctx)
		host := g.Request.Host
		if !canvasHost.MatchString(host) {
			ctx.SetStatus(400)
			return
		}
		prefix := host + "/api/canvas/frame/" + in.Token + "/"
		canvas.ServeFrame(g.Writer, g.Request, frame, strings.TrimPrefix(in.Path, "/"), canvas.ServeOptions{Sources: "http://" + prefix + " https://" + prefix})
	}}, nil
}

func (d Deps) canvasReport(in *contract.CanvasReportRequest) (any, error) {
	if in.Body.Closed {
		return closeCanvasLease(in.SessionID, in.Body.Token)
	}
	claim, frame, err := d.canvasClaim(in.Body.Token)
	if err != nil {
		return nil, err
	}
	if claim.Session != in.SessionID {
		return nil, huma.Error403Forbidden("canvas frame belongs to another session")
	}
	if claim.Stamp != in.Body.Stamp || claim.Stamp != canvas.Stamp(claim.Workspace, frame.Root) {
		return nil, huma.Error409Conflict("canvas frame has changed")
	}
	console := make([]canvas.ConsoleEntry, 0, len(in.Body.Console))
	for _, entry := range in.Body.Console {
		console = append(console, canvas.ConsoleEntry{Level: entry.Level, Message: entry.Message})
	}
	if !canvasLeases.Report(in.Body.Token, time.Now(), false, func() {
		canvas.DefaultReports().Put(canvas.Report{SessionID: claim.Session, FrameID: canvas.ReportKey(canvas.Reference{File: claim.File, Frame: claim.Frame}), Lease: in.Body.Token, Stamp: claim.Stamp, Loaded: in.Body.Loaded, Title: in.Body.Title, Console: console})
	}) {
		return nil, huma.Error404NotFound("invalid canvas frame")
	}
	return &contract.CanvasReportResponse{}, nil
}

func closeCanvasLease(sessionID, token string) (*contract.CanvasReportResponse, error) {
	claim, ok := canvasLeases.Get(token, time.Now())
	if !ok {
		return nil, huma.Error404NotFound("invalid canvas frame")
	}
	if claim.Session != sessionID {
		return nil, huma.Error403Forbidden("canvas frame belongs to another session")
	}
	// Revocation applies to the lease even if its files or board entry have changed.
	if !canvasLeases.Report(token, time.Now(), true, func() {
		canvas.DefaultReports().Put(canvas.Report{SessionID: claim.Session, FrameID: canvas.ReportKey(canvas.Reference{File: claim.File, Frame: claim.Frame}), Lease: token, Stamp: claim.Stamp, Closed: true})
	}) {
		return nil, huma.Error404NotFound("invalid canvas frame")
	}
	return &contract.CanvasReportResponse{}, nil
}
