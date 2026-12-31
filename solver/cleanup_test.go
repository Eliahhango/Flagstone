package solver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanupOrphanedServices(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "docker.log")
	script := `#!/bin/sh
echo "$@" >> "$DOCKER_LOG"
case "$1" in
ps)
  case "$4" in
  label=flagstone.run) echo "img1" ;;
  label=com.docker.compose.project) echo "comp1" ;;
  esac
  ;;
inspect) echo "flagstone-run-7" ;;
rm) exit 0 ;;
esac
`
	docker := filepath.Join(dir, "docker")
	if err := os.WriteFile(docker, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_LOG", logPath)

	svc := &Service{}
	if n := svc.CleanupOrphanedServices(context.Background()); n != 2 {
		t.Fatalf("expected 2 removed containers, got %d", n)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	if !strings.Contains(log, "rm -f img1 comp1") && !strings.Contains(log, "rm -f comp1 img1") {
		t.Fatalf("expected rm -f for both containers, log:\n%s", log)
	}
}
