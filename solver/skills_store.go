package solver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
	"github.com/Eliahhango/Flagstone/security"
)

const (
	maxSkillFileBytes = 256 << 10
	// Skill names match the routed playbook categories and custom category
	// playbooks: lowercase letters, digits, and hyphens.
)

var skillNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// SkillInfo is the metadata for one flat markdown playbook in skillsDir.
type SkillInfo struct {
	Name      string    `json:"name"`
	File      string    `json:"file"`
	Bytes     int64     `json:"bytes"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SkillDetail is a playbook with its full markdown content.
type SkillDetail struct {
	SkillInfo
	Content string `json:"content"`
}

func (s *Service) skillsDirPath() (string, error) {
	dir := strings.TrimSpace(s.skillsDir)
	if dir == "" {
		return "", errors.New("skills directory is not configured")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return abs, nil
}

func validSkillName(name string) error {
	if !skillNameRe.MatchString(name) {
		return errors.New("skill name must be 1-40 lowercase letters, digits, or hyphens, starting with a letter or digit")
	}
	if name == "provenance" {
		return errors.New("skill name \"provenance\" is reserved")
	}
	return nil
}

// ListSkills lists markdown playbooks in skillsDir. PROVENANCE.md is excluded.
func (s *Service) ListSkills() ([]SkillInfo, error) {
	dir, err := s.skillsDirPath()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []SkillInfo{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []SkillInfo{}
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ".md")
		if name == e.Name() || validSkillName(name) != nil {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil || !info.Mode().IsRegular() {
			continue
		}
		out = append(out, SkillInfo{
			Name: name, File: e.Name(), Bytes: info.Size(), UpdatedAt: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ReadSkill returns one playbook by name.
func (s *Service) ReadSkill(name string) (SkillDetail, error) {
	if err := validSkillName(name); err != nil {
		return SkillDetail{}, err
	}
	dir, err := s.skillsDirPath()
	if err != nil {
		return SkillDetail{}, err
	}
	rel := name + ".md"
	data, err := security.ReadFileWithin(dir, rel, maxSkillFileBytes)
	if errors.Is(err, os.ErrNotExist) {
		return SkillDetail{}, db.ErrNotFound
	}
	if err != nil {
		return SkillDetail{}, err
	}
	info, err := os.Stat(filepath.Join(dir, rel))
	if err != nil {
		return SkillDetail{}, err
	}
	return SkillDetail{
		SkillInfo: SkillInfo{Name: name, File: rel, Bytes: int64(len(data)), UpdatedAt: info.ModTime()},
		Content:   string(data),
	}, nil
}

// SaveSkill creates or updates skills/<name>.md through the confined write
// path. The change is audit-logged and takes effect on the next solver prompt.
func (s *Service) SaveSkill(ctx context.Context, actor, name, content string) (SkillDetail, error) {
	if err := validSkillName(name); err != nil {
		return SkillDetail{}, err
	}
	if len(content) > maxSkillFileBytes {
		return SkillDetail{}, fmt.Errorf("skill content exceeds %d bytes", maxSkillFileBytes)
	}
	if !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return SkillDetail{}, errors.New("skill content must be UTF-8 text without NUL bytes")
	}
	if strings.TrimSpace(content) == "" {
		return SkillDetail{}, errors.New("content is required")
	}
	dir, err := s.skillsDirPath()
	if err != nil {
		return SkillDetail{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return SkillDetail{}, err
	}
	rel := name + ".md"
	_, statErr := os.Stat(filepath.Join(dir, rel))
	existed := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return SkillDetail{}, statErr
	}
	if _, err := security.WriteFileWithin(dir, rel, []byte(content), 0o644); err != nil {
		return SkillDetail{}, err
	}
	info, err := os.Stat(filepath.Join(dir, rel))
	if err != nil {
		return SkillDetail{}, err
	}
	action := "skill.update"
	if !existed {
		action = "skill.create"
	}
	s.audit(ctx, actor, action, 0, "skill:"+name, map[string]any{
		"name": name, "file": rel, "bytes": len(content), "created": !existed,
	})
	logbuf.Infof("skills", "saved skill playbook %q (%d bytes)", name, len(content))
	return SkillDetail{
		SkillInfo: SkillInfo{Name: name, File: rel, Bytes: int64(len(content)), UpdatedAt: info.ModTime()},
		Content:   content,
	}, nil
}
