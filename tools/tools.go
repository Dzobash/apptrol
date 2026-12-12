//go:build tools

// Package tools pins the govulncheck version this repository scans with, so
// Dependabot keeps it current; the blank import makes the requirement direct
// (QA-01, QA-05, ADR 0050).
package tools

import _ "golang.org/x/vuln/cmd/govulncheck"
