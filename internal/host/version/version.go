// Package version formats the version facts the Go toolchain stamped into the
// binary. versioninfo reads them from debug.ReadBuildInfo — the module version,
// the VCS revision and whether the tree was dirty — so nothing here is injected
// with -ldflags and there is no second source to drift from.
package version

import (
	"strings"

	"github.com/earthboundkid/versioninfo/v2"
)

// Short is the version to show a person. A tagged build reports its tag; a
// build from a checkout reports the short revision. versioninfo's own Short
// glue repeats the commit and the dirty marker that a checkout's pseudo-version
// already carries, so this names each fact once.
func Short() string {
	version := versioninfo.Version
	if version != "" && version != "(devel)" && !strings.HasPrefix(version, "v0.0.0-") {
		if versioninfo.DirtyBuild && !strings.HasSuffix(version, "+dirty") {
			return version + "-dirty"
		}
		return version
	}

	revision := versioninfo.Revision
	if revision == "" || revision == "unknown" {
		return "devel"
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if versioninfo.DirtyBuild {
		return "rev " + revision + "-dirty"
	}
	return "rev " + revision
}

// Token is Short shaped for HTTP headers and protocol fields. A User-Agent
// product token cannot carry the space: "rev abc1234" would read as two
// products. Every outbound identity (LLM user agents, MCP and ACP client info)
// uses this form.
func Token() string { return strings.ReplaceAll(Short(), " ", "-") }
