package enhancement

import (
	"os/exec"
	"strings"
	"testing"
)

// The engine packages must stay free of the application: no Wails, SQLite,
// storage, camera, app or network code (PE-2 models must not leak in either).
func TestEnhancementPackagesHaveNoApplicationDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/st-mich43l/apexvoid-photobooth/internal/enhancement/...").Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, banned := range []string{"wailsapp", "modernc.org/sqlite", "/internal/storage", "/internal/camera", "/internal/app", "/internal/capture", "/internal/sessions", "net/http", "os/exec"} {
			if strings.Contains(dep, banned) {
				t.Errorf("internal/enhancement depends on %s", dep)
			}
		}
	}
}
