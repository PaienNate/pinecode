package reference

import (
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedUIHasLocalAssetsOnly(t *testing.T) {
	required := []string{
		"index.html",
		"admin.html",
		"reset-password.html",
		"oauth-authorize.html",
		"oauth-callback.html",
		"assets/tailwind.min.css",
		"assets/vue.global.prod.js",
	}
	for _, name := range required {
		data, err := fs.ReadFile(Static, name)
		if err != nil {
			t.Fatalf("missing embedded asset %q: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("embedded asset %q is empty", name)
		}
		if strings.HasSuffix(name, ".html") {
			content := string(data)
			if strings.Contains(content, "cdn.tailwindcss.com") || strings.Contains(content, "unpkg.com") {
				t.Fatalf("%q still references external CDN", name)
			}
			if name == "index.html" && strings.Contains(content, "/admin.html") {
				t.Fatalf("index.html should keep /admin.html as a hidden entry")
			}
			if name == "admin.html" && !strings.Contains(content, "X-Auth-Token-Encoding") {
				t.Fatalf("admin.html must encode non-ASCII admin tokens safely")
			}
		}
	}
}
