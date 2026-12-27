package server

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
)

var adminKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,47}$`)
var envKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validAdminKey(key string) bool {
	if !adminKeyPattern.MatchString(key) {
		return false
	}
	return !strings.Contains(key, "--") && !strings.HasSuffix(key, "-")
}

func cleanRequired(value, field string, maxRunes int) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	if len([]rune(value)) > maxRunes {
		return "", fmt.Errorf("%s exceeds %d characters", field, maxRunes)
	}
	return value, nil
}

func cleanOptional(value, field string, maxRunes int) (string, error) {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > maxRunes {
		return "", fmt.Errorf("%s exceeds %d characters", field, maxRunes)
	}
	return value, nil
}

func validateHTTPURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("url is required")
	}
	if len(raw) > 2048 {
		return "", errors.New("url exceeds 2048 characters")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("url must be a valid http:// or https:// URL")
	}
	return raw, nil
}

func isEOF(err error) bool {
	return errors.Is(err, io.EOF)
}
