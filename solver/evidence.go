package solver

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Eliahhango/Flagstone/db"
	"github.com/Eliahhango/Flagstone/logbuf"
)

const (
	trafficLogRel      = ".flagstone/traffic.jsonl"
	evidenceGraphRel   = ".flagstone/evidence_graph.json"
	maxTrafficLogBytes = 16 << 20
)

// trafficLogMu serializes hash-chain appends across scan/fuzz workers.
var trafficLogMu sync.Mutex

// TrafficRecord is one network or scan exchange bound to a solver run. Records
// are hash-chained so a report can prove the evidence was not silently edited.
type TrafficRecord struct {
	Seq             int    `json:"seq"`
	Timestamp       string `json:"ts"`
	RunID           int64  `json:"run_id,omitempty"`
	Action          string `json:"action"`
	Target          string `json:"target"`
	Method          string `json:"method,omitempty"`
	RequestSHA256   string `json:"request_sha256,omitempty"`
	RequestBytes    int    `json:"request_bytes,omitempty"`
	RequestPreview  string `json:"request_preview,omitempty"`
	ResponseStatus  int    `json:"response_status,omitempty"`
	ResponseSHA256  string `json:"response_sha256,omitempty"`
	ResponseBytes   int    `json:"response_bytes,omitempty"`
	ResponsePreview string `json:"response_preview,omitempty"`
	DurationMS      int    `json:"duration_ms,omitempty"`
	Error           string `json:"error,omitempty"`
	PrevHash        string `json:"prev_hash"`
	Hash            string `json:"hash"`
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func trafficRecordHash(r TrafficRecord) string {
	copy := r
	copy.Hash = ""
	raw, _ := json.Marshal(copy)
	return sha256Hex(raw)
}

func readTrafficRecords(dir string) ([]TrafficRecord, bool) {
	if strings.TrimSpace(dir) == "" {
		return nil, true
	}
	path := filepath.Join(dir, filepath.FromSlash(trafficLogRel))
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []TrafficRecord{}, true
		}
		return []TrafficRecord{}, false
	}
	defer f.Close()
	out := []TrafficRecord{}
	valid := true
	prev := ""
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64<<10), 512<<10)
	seq := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec TrafficRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			valid = false
			continue
		}
		seq++
		if rec.Seq != seq || rec.PrevHash != prev || rec.Hash != trafficRecordHash(rec) {
			valid = false
		}
		prev = rec.Hash
		out = append(out, rec)
	}
	if scanner.Err() != nil {
		valid = false
	}
	return out, valid
}

// appendTrafficRecord adds one hash-chained record to the workspace evidence
// log. It reads the current tail so concurrent runs on the same challenge stay
// append-only and detectable if edited.
func appendTrafficRecord(dir string, rec TrafficRecord) error {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	trafficLogMu.Lock()
	defer trafficLogMu.Unlock()
	records, _ := readTrafficRecords(dir)
	seq := len(records) + 1
	prev := ""
	if len(records) > 0 {
		prev = records[len(records)-1].Hash
	}
	rec.Seq = seq
	rec.PrevHash = prev
	rec.Hash = ""
	if rec.Timestamp == "" {
		rec.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	rec.Hash = trafficRecordHash(rec)
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	dirPath := filepath.Join(dir, ".flagstone")
	if err := os.MkdirAll(dirPath, 0o750); err != nil {
		return err
	}
	path := filepath.Join(dir, filepath.FromSlash(trafficLogRel))
	if info, statErr := os.Stat(path); statErr == nil && info.Size() > maxTrafficLogBytes {
		return fmt.Errorf("traffic evidence log exceeds %d bytes", maxTrafficLogBytes)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return err
	}
	return nil
}

func recordTraffic(dir string, rec TrafficRecord) {
	if err := appendTrafficRecord(dir, rec); err != nil {
		logbuf.Warnf("solver", "record traffic evidence failed: %v", err)
	}
}

func previewText(raw []byte, max int) string {
	if max <= 0 {
		return ""
	}
	if len(raw) > max {
		raw = raw[:max]
	}
	s := strings.ToValidUTF8(string(raw), "?")
	s = strings.Join(strings.Fields(s), " ")
	if len([]rune(s)) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// proofLevel gives a report an honest verification grade:
// verified = accepted by server/platform, observed = recorded tool/network
// evidence exists, claimed = assertion without recorded evidence.
func proofLevel(verified bool, trafficCount, observedSteps int) string {
	if verified {
		return "verified"
	}
	if trafficCount > 0 || observedSteps > 0 {
		return "observed"
	}
	return "claimed"
}

// FindingBundle is the exportable, self-contained evidence package for a
// finding. It includes the report, traffic chain, artifact hashes and excerpts
// of the writeup and PoC.
type FindingBundle struct {
	GeneratedAt       string           `json:"generated_at"`
	Finding           db.Finding       `json:"finding"`
	Challenge         *db.Challenge    `json:"challenge,omitempty"`
	ProofLevel        string           `json:"proof_level"`
	Traffic           []TrafficRecord  `json:"traffic"`
	TrafficCount      int              `json:"traffic_count"`
	TrafficChainValid bool             `json:"traffic_chain_valid"`
	TrafficLogSHA256  string           `json:"traffic_log_sha256,omitempty"`
	Artifacts         []map[string]any `json:"artifacts"`
	Writeup           string           `json:"writeup,omitempty"`
	PoC               string           `json:"poc,omitempty"`
	EvidenceGraph     json.RawMessage  `json:"evidence_graph,omitempty"`
	BundleSHA256      string           `json:"bundle_sha256,omitempty"`
}

// BuildFindingBundle collects the report and its workspace evidence. The
// returned SHA-256 covers the bundle without the hash field itself.
func (s *Service) BuildFindingBundle(ctx context.Context, f db.Finding) (FindingBundle, error) {
	b := FindingBundle{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Finding:     f,
		ProofLevel:  f.ProofLevel,
		Traffic:     []TrafficRecord{},
		Artifacts:   []map[string]any{},
	}
	if b.ProofLevel == "" {
		b.ProofLevel = "claimed"
	}
	var dir string
	if f.ChallengeID != nil {
		ch, err := s.store.GetChallenge(ctx, *f.ChallengeID)
		if err == nil {
			b.Challenge = &ch
			if d, derr := s.challengeDir(ch.ID); derr == nil {
				dir = d
			}
		}
	}
	if dir != "" {
		records, valid := readTrafficRecords(dir)
		b.Traffic = records
		b.TrafficCount = len(records)
		b.TrafficChainValid = valid
		if raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(trafficLogRel))); err == nil {
			b.TrafficLogSHA256 = sha256Hex(raw)
		}
		if raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(evidenceGraphRel))); err == nil && json.Valid(raw) {
			b.EvidenceGraph = json.RawMessage(raw)
		}
		if files, err := listWorkspaceFiles(dir); err == nil {
			for _, rel := range files {
				if rel == trafficLogRel || rel == evidenceGraphRel {
					continue
				}
				abs, jerr := safeJoin(dir, rel)
				if jerr != nil {
					continue
				}
				if info, serr := os.Stat(abs); serr == nil && info.Mode().IsRegular() {
					sum := ""
					if s, herr := fileSHA256(dir, rel); herr == nil {
						sum = s
					}
					b.Artifacts = append(b.Artifacts, map[string]any{
						"path": rel, "bytes": info.Size(), "sha256": sum,
					})
				}
			}
		}
		if strings.TrimSpace(f.WriteupPath) != "" {
			if clean, err := cleanRelPath(f.WriteupPath); err == nil {
				if data, rerr := readTextFile(dir, clean, 512<<10); rerr == nil {
					b.Writeup = data
				}
			}
		}
		if strings.TrimSpace(f.PocPath) != "" {
			if clean, err := cleanRelPath(f.PocPath); err == nil {
				if data, rerr := readTextFile(dir, clean, 512<<10); rerr == nil {
					b.PoC = data
				}
			}
		}
	}
	if b.PoC == "" && strings.TrimSpace(f.PocContent) != "" {
		b.PoC = f.PocContent
	}
	// Hash the bundle before filling BundleSHA256.
	copy := b
	copy.BundleSHA256 = ""
	raw, err := json.Marshal(copy)
	if err != nil {
		return FindingBundle{}, err
	}
	b.BundleSHA256 = sha256Hex(raw)
	return b, nil
}
