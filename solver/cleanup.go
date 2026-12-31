package solver

import (
	"context"
	"os/exec"
	"strings"

	"github.com/Eliahhango/Flagstone/logbuf"
)

// CleanupOrphanedServices removes Docker containers left by a previous hard
// crash. Image services carry the flagstone.run label; compose services use a
// flagstone-run-<id> project name. It returns the number of removed containers.
func (s *Service) CleanupOrphanedServices(ctx context.Context) int {
	docker, err := exec.LookPath("docker")
	if err != nil {
		return 0
	}
	ids := map[string]bool{}
	if out, err := exec.CommandContext(ctx, docker, "ps", "-aq", "--filter", "label=flagstone.run").Output(); err == nil {
		for _, id := range strings.Fields(string(out)) {
			ids[id] = true
		}
	}
	if out, err := exec.CommandContext(ctx, docker, "ps", "-aq", "--filter", "label=com.docker.compose.project").Output(); err == nil {
		for _, id := range strings.Fields(string(out)) {
			if ids[id] {
				continue
			}
			project, ierr := exec.CommandContext(ctx, docker, "inspect", "--format", `{{index .Config.Labels "com.docker.compose.project"}}`, id).Output()
			if ierr != nil {
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(string(project)), "flagstone-run-") {
				ids[id] = true
			}
		}
	}
	if len(ids) == 0 {
		return 0
	}
	args := []string{"rm", "-f"}
	for id := range ids {
		args = append(args, id)
	}
	if out, err := exec.CommandContext(ctx, docker, args...).CombinedOutput(); err != nil {
		logbuf.Warnf("solver", "remove orphaned challenge containers failed: %v: %s", err, strings.TrimSpace(string(out)))
		return 0
	}
	logbuf.Infof("solver", "removed %d orphaned challenge container(s) after restart", len(ids))
	return len(ids)
}
