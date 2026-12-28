package version

import (
	"runtime"
	"strings"
	"testing"
)

func TestGetAndString(t *testing.T) {
	info := Get()
	if info.Version == "" || info.GoVersion != runtime.Version() || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
		t.Fatalf("unexpected version info: %+v", info)
	}
	s := String()
	if !strings.Contains(s, info.Version) || !strings.Contains(s, info.OS+"/"+info.Arch) {
		t.Fatalf("unexpected String() output: %q", s)
	}
}
