package desktop

import (
	"reflect"
	"testing"
)

func TestParseEditorTemplate(t *testing.T) {
	t.Parallel()

	argv, err := parseEditorTemplate(`"C:\Program Files\IDE\ide.exe" --reuse-window ${path}`, "/repo/app")
	if err != nil {
		t.Fatalf("parseEditorTemplate: %v", err)
	}
	want := []string{`C:\Program Files\IDE\ide.exe`, "--reuse-window", "/repo/app"}
	if !reflect.DeepEqual(argv, want) {
		t.Fatalf("got %v, want %v", argv, want)
	}

	// Implicit trailing path when ${path} omitted.
	argv2, err := parseEditorTemplate(`code -n`, "/repo/app")
	if err != nil {
		t.Fatalf("parseEditorTemplate implicit: %v", err)
	}
	want2 := []string{"code", "-n", "/repo/app"}
	if !reflect.DeepEqual(argv2, want2) {
		t.Fatalf("got %v, want %v", argv2, want2)
	}
}
