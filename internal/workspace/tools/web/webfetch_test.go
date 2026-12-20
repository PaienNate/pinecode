package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The guard is what keeps a model from reading this machine's own services,
// which is why each class of address is named on its own.
func TestValidateFetchURLRefusesNonPublicDestinations(t *testing.T) {
	cases := []string{
		"http://127.0.0.1/",
		"http://localhost:4007/api/session",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.1.2.3/",
		"http://192.168.0.1/",
		"http://172.16.0.1/",
		"http://[::1]/",
		"http://0.0.0.0/",
		"http://100.100.100.200/",
		"file:///etc/passwd",
		"ftp://example.com/",
		"http://user:pass@example.com/",
		"http://service.local/",
	}

	for _, raw := range cases {
		if _, err := ValidateFetchURL(context.Background(), raw); err == nil {
			t.Errorf("ValidateFetchURL(%q) allowed a destination it must refuse", raw)
		} else if !errors.Is(err, ErrDisallowedURL) && !strings.Contains(err.Error(), "no such host") {
			t.Errorf("ValidateFetchURL(%q) = %v, want ErrDisallowedURL", raw, err)
		}
	}
}

func TestValidateFetchURLRefusesEmptyAndMalformedInput(t *testing.T) {
	for _, raw := range []string{"", "   ", "://nope", "example.com"} {
		if _, err := ValidateFetchURL(context.Background(), raw); err == nil {
			t.Errorf("ValidateFetchURL(%q) allowed a URL it must refuse", raw)
		}
	}
}

// A public address is judged by its host and scheme alone here; the tests never
// reach the network.
func TestValidateFetchURLAcceptsAPublicLiteral(t *testing.T) {
	if _, err := ValidateFetchURL(context.Background(), "http://93.184.216.34/page"); err != nil {
		t.Fatalf("ValidateFetchURL refused a public address: %v", err)
	}
}

func TestValidateFetchURLSkipsIPGuardWhenDisabled(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1/", "http://198.18.2.215/page", "http://localhost:4007/"} {
		if _, err := validateFetchURL(context.Background(), raw, false); err != nil {
			t.Errorf("validateFetchURL(%q, false) = %v, want nil", raw, err)
		}
		if _, err := validateFetchURL(context.Background(), raw, true); err == nil {
			t.Errorf("validateFetchURL(%q, true) allowed a destination it must refuse", raw)
		}
	}
	if _, err := validateFetchURL(context.Background(), "ftp://127.0.0.1/", false); err == nil {
		t.Error("scheme check must stay enabled when the IP guard is off")
	}
}

func TestFetchPageRespectsIPGuardToggle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "hello")
	}))
	defer server.Close()

	if _, _, _, err := fetchPage(context.Background(), server.URL, 5*time.Second, true); err == nil {
		t.Fatal("fetchPage with IP guard enabled should refuse a loopback server")
	}
	body, _, _, err := fetchPage(context.Background(), server.URL, 5*time.Second, false)
	if err != nil {
		t.Fatalf("fetchPage with IP guard disabled: %v", err)
	}
	if string(body) != "hello" {
		t.Fatalf("fetchPage body = %q, want hello", body)
	}
}

func TestHTMLToMarkdownKeepsTheStructureOfAnArticle(t *testing.T) {
	source := `<!doctype html><html><head><title>t</title><style>.x{}</style></head>
<body><nav>skip me</nav>
<h1>Title</h1>
<p>Hello <strong>world</strong> and <a href="https://example.com">a link</a>.</p>
<ul><li>one</li><li>two</li></ul>
<pre><code>go build ./...</code></pre>
<script>alert(1)</script>
</body></html>`

	md, err := HTMLToMarkdown(source)
	if err != nil {
		t.Fatalf("HTMLToMarkdown: %v", err)
	}

	for _, want := range []string{
		"# Title",
		"Hello **world** and [a link](https://example.com).",
		"- one",
		"- two",
		"```\ngo build ./...\n```",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown is missing %q:\n%s", want, md)
		}
	}
	for _, unwanted := range []string{"alert(1)", "skip me", ".x{}"} {
		if strings.Contains(md, unwanted) {
			t.Errorf("markdown kept %q, which is not article text:\n%s", unwanted, md)
		}
	}
}

func TestHTMLToMarkdownOfPlainTextIsEmpty(t *testing.T) {
	if got, err := HTMLToMarkdown("   "); err != nil || got != "" {
		t.Fatalf("HTMLToMarkdown(blank) = %q, %v; want empty", got, err)
	}
}

func TestContentKindOfSeparatesHTMLTextAndBinary(t *testing.T) {
	if got := contentKindOf([]byte("<!doctype html><html><body>x</body></html>")); got != contentKindHTML {
		t.Errorf("contentKindOf(html) = %v, want HTML", got)
	}
	if got := contentKindOf([]byte("plain prose, no markup")); got != contentKindText {
		t.Errorf("contentKindOf(text) = %v, want text", got)
	}
	if got := contentKindOf([]byte("PNG\x00\x01\x02")); got != contentKindBinary {
		t.Errorf("contentKindOf(binary) = %v, want binary", got)
	}
}
