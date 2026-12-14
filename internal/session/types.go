// Package session reads Claude Code session logs (~/.claude/projects/<slug>/*.jsonl).
package session

type ProjectInfo struct {
	CCProjectDir       string
	OriginalProjectDir string
	// No session in this project has a real cwd, so the path came from the lossy slug.
	PathInferred bool
	// OriginalProjectDir no longer exists on disk (checked when the list loads).
	PathMissing bool
}

type SessionInfo struct {
	CCProjectDir       string
	OriginalProjectDir string
	// This session's file has no cwd (e.g. opened and left without any message).
	CwdInferred bool
	// OriginalProjectDir encodes to this session's project dir slug, so `claude -r` can find it from there.
	CwdMatched bool
	Name       string
	ID         string
	// ISO-8601 UTC timestamp; compared as a string.
	LastTime string
	FileSize int64
}

type ProjectWithSessions struct {
	Project  *ProjectInfo
	Sessions []*SessionInfo // newest first
}
