package contractimpl

import (
	"context"
	"time"

	"auth/api/contract"
	"auth/internal/host/version"
)

func buildServerVersionBody(info version.Info, upd version.UpdateStatus) contract.ServerVersionInfo {
	body := contract.ServerVersionInfo{
		Version:   info.Version,
		Core:      info.Core,
		Channel:   info.Channel,
		Commit:    info.Commit,
		Dirty:     info.Dirty,
		GoVersion: info.GoVersion,
		Update: contract.ServerVersionUpdate{
			Checked:       upd.Checked,
			LatestVersion: upd.LatestVersion,
			ReleaseURL:    upd.ReleaseURL,
			HasUpdate:     upd.HasUpdate,
			Error:         upd.Error,
		},
	}
	if !info.PublishedAt.IsZero() {
		body.PublishedAt = info.PublishedAt.UTC().Format(time.RFC3339)
	}
	if !upd.CheckedAt.IsZero() {
		body.Update.CheckedAt = upd.CheckedAt.UTC().Format(time.RFC3339)
	}
	if !upd.LatestPublishedAt.IsZero() {
		body.Update.LatestPublishedAt = upd.LatestPublishedAt.UTC().Format(time.RFC3339)
	}
	return body
}

func (d Deps) serverVersion() (any, error) {
	info := version.Current()
	upd := version.DefaultChecker().Cached()
	return &contract.ServerVersionResponse{
		Body: buildServerVersionBody(info, upd),
	}, nil
}

func (d Deps) serverVersionCheck(ctx context.Context) (any, error) {
	info := version.Current()
	upd := version.DefaultChecker().Check(ctx, true)
	return &contract.ServerVersionResponse{
		Body: buildServerVersionBody(info, upd),
	}, nil
}
