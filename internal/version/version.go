package version

import (
	"fmt"
	"runtime"
)

// Build-time variables overridden via -ldflags.
var (
	Version   = "2.0.0-dev"
	Commit    = "none"
	BuildDate = "unknown"
)

// Info describes the compiled application version and runtime target.
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	GoVersion string `json:"goVersion"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

// Get returns structured version metadata for the current binary.
func Get() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}
}

// String formats version metadata as a single human-readable line.
func String() string {
	i := Get()
	return fmt.Sprintf("netivo-db-backup %s (commit=%s, built=%s, %s, %s/%s)",
		i.Version, i.Commit, i.BuildDate, i.GoVersion, i.OS, i.Arch)
}
