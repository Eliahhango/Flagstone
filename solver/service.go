package solver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
)

type runningService struct {
	runID int64
	typ   string
	name  string
	dir   string
	ports []int
	cmd   *exec.Cmd
}

const dockerImageRe = `^[A-Za-z0-9][A-Za-z0-9._/:@-]{0,299}$`

var serviceImageRe = regexp.MustCompile(dockerImageRe)

func validateChallengeService(in *db.ChallengeService) (*db.ChallengeService, error) {
	if in == nil {
		return nil, nil
	}
	typ := strings.ToLower(strings.TrimSpace(in.Type))
	if typ == "" {
		return nil, nil
	}
	svc := &db.ChallengeService{Type: typ}
	switch typ {
	case "compose":
		clean, err := cleanRelPath(in.ComposeFile)
		if err != nil {
			return nil, fmt.Errorf("service compose_file: %w", err)
		}
		svc.ComposeFile = clean
	case "image":
		image := strings.TrimSpace(in.Image)
		if image == "" || !serviceImageRe.MatchString(image) {
			return nil, errors.New("service image must be a valid container image reference")
		}
		svc.Image = image
	case "command":
		cmd := strings.TrimSpace(in.Command)
		if cmd == "" || len(cmd) > 2000 || strings.ContainsRune(cmd, 0) {
			return nil, errors.New("service command must be 1-2000 characters without NUL bytes")
		}
		svc.Command = cmd
	default:
		return nil, errors.New("service type must be compose, image, or command")
	}
	if len(in.Ports) > 8 {
		return nil, errors.New("service allows at most 8 ports")
	}
	seen := map[int]bool{}
	for _, p := range in.Ports {
		if p < 1 || p > 65535 {
			return nil, errors.New("service ports must be 1-65535")
		}
		if !seen[p] {
			seen[p] = true
			svc.Ports = append(svc.Ports, p)
		}
	}
	return svc, nil
}

// startChallengeService starts an optional local challenge service for a run.
// Compose and image services use Docker with ports published on 127.0.0.1 only;
// when Docker is missing this returns a visible error instead of pretending the
// service is running.
func (s *Service) startChallengeService(ctx context.Context, ch db.Challenge, runID int64) (*runningService, error) {
	if ch.Service == nil || ch.Service.Type == "" {
		return nil, nil
	}
	dir, err := s.challengeDir(ch.ID)
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("flagstone-run-%d", runID)
	inst := &runningService{runID: runID, typ: ch.Service.Type, name: name, dir: dir, ports: ch.Service.Ports}
	switch ch.Service.Type {
	case "compose":
		docker, lerr := exec.LookPath("docker")
		if lerr != nil {
			return nil, errors.New("challenge service type compose requires docker, which is not available in this environment")
		}
		composeAbs, serr := safeJoin(dir, ch.Service.ComposeFile)
		if serr != nil {
			return nil, serr
		}
		if _, serr := os.Stat(composeAbs); serr != nil {
			return nil, fmt.Errorf("compose file %q not found in challenge workspace", ch.Service.ComposeFile)
		}
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, docker, "compose", "-f", composeAbs, "-p", name, "up", "-d", "--remove-orphans")
		cmd.Dir = dir
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			return nil, fmt.Errorf("docker compose up failed: %w: %s", runErr, strings.TrimSpace(string(out)))
		}
	case "image":
		docker, lerr := exec.LookPath("docker")
		if lerr != nil {
			return nil, errors.New("challenge service type image requires docker, which is not available in this environment")
		}
		args := []string{"run", "-d", "--rm", "--name", name, "--label", "flagstone.run=" + fmt.Sprintf("%d", runID)}
		for _, p := range ch.Service.Ports {
			args = append(args, "-p", fmt.Sprintf("127.0.0.1:%d:%d", p, p))
		}
		args = append(args, ch.Service.Image)
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, docker, args...)
		cmd.Dir = dir
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			return nil, fmt.Errorf("docker run service failed: %w: %s", runErr, strings.TrimSpace(string(out)))
		}
	case "command":
		bwrap, lerr := exec.LookPath("bwrap")
		if lerr != nil {
			return nil, errors.New("challenge service type command requires bubblewrap (bwrap)")
		}
		sh, lerr := exec.LookPath("sh")
		if lerr != nil {
			return nil, errors.New("sh is not installed")
		}
		argv := []string{
			"--ro-bind", "/", "/",
			"--tmpfs", "/home", "--tmpfs", "/root", "--tmpfs", "/var", "--tmpfs", "/opt", "--tmpfs", "/tmp",
		}
		// Mask Flagstone state before re-binding the challenge workspace.
		argv = append(argv, bwrapMaskArgs(s.sandboxMaskPaths())...)
		argv = append(argv,
			"--bind", dir, dir,
			"--dev", "/dev", "--proc", "/proc",
			"--unshare-pid", "--die-with-parent", "--new-session",
			"--setenv", "PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
			"--setenv", "HOME", dir, "--setenv", "TMPDIR", dir,
			"--chdir", dir, sh, "-lc", ch.Service.Command,
		)
		cmd := exec.Command(bwrap, argv...)
		cmd.Dir = dir
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Stdout = nil
		cmd.Stderr = nil
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start challenge command failed: %w", err)
		}
		inst.cmd = cmd
		time.Sleep(250 * time.Millisecond)
	default:
		return nil, fmt.Errorf("unsupported challenge service type %q", ch.Service.Type)
	}
	s.mu.Lock()
	s.services[runID] = inst
	s.mu.Unlock()
	logbuf.Infof("solver", "run #%d started local challenge service type=%s ports=%v", runID, inst.typ, inst.ports)
	return inst, nil
}

func (s *Service) stopChallengeService(runID int64) {
	s.mu.Lock()
	inst := s.services[runID]
	delete(s.services, runID)
	s.mu.Unlock()
	if inst == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	switch inst.typ {
	case "compose":
		if docker, err := exec.LookPath("docker"); err == nil {
			// Clean up all containers labelled with this compose project name.
			cleanup := exec.CommandContext(ctx, docker, "ps", "-aq", "--filter", "label=com.docker.compose.project="+inst.name)
			if out, err := cleanup.Output(); err == nil {
				ids := strings.Fields(string(out))
				if len(ids) > 0 {
					args := append([]string{"rm", "-f"}, ids...)
					_ = exec.CommandContext(ctx, docker, args...).Run()
				}
			}
		}
	case "image":
		if docker, err := exec.LookPath("docker"); err == nil {
			_ = exec.CommandContext(ctx, docker, "rm", "-f", inst.name).Run()
		}
	case "command":
		if inst.cmd != nil && inst.cmd.Process != nil {
			_ = syscall.Kill(-inst.cmd.Process.Pid, syscall.SIGKILL)
			_, _ = inst.cmd.Process.Wait()
		}
	}
	logbuf.Infof("solver", "run #%d stopped local challenge service type=%s", runID, inst.typ)
}

func (s *Service) localServiceActive(runID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.services[runID]
	return ok
}

func (s *Service) servicePortsForRun(runID int64) []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if inst, ok := s.services[runID]; ok {
		return append([]int{}, inst.ports...)
	}
	return nil
}

// servicePromptSection tells the model which loopback ports are available.
func (s *Service) servicePromptSection(runID int64) string {
	ports := s.servicePortsForRun(runID)
	if len(ports) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Local challenge service\n")
	b.WriteString("Flagstone started the challenge service locally. These loopback targets are pre-approved in this run's scope:\n")
	for _, p := range ports {
		fmt.Fprintf(&b, "- 127.0.0.1:%d (tcp, http)\n", p)
	}
	b.WriteString("Use tcp_session/http_session against 127.0.0.1 ports; stay on loopback and do not contact external hosts.\n")
	return b.String()
}
