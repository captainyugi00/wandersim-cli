package domain

import "github.com/captainyugi00/wandersim-cli/internal/enum"

// FileChange is how a file differs from its base.
type FileChange uint8

// File changes.
const (
	FileModified FileChange = iota
	FileAdded
	FileDeleted
	FileRenamed
)

var fileChanges = enum.New[FileChange]("file change", "modified", "added", "deleted", "renamed")

func (c FileChange) String() string { return fileChanges.Name(c) }

// FileStat summarises one changed file. Binary files and files over the
// size limit have no line counts worth showing and no rendered diff.
type FileStat struct {
	Path string
	// OldPath is set for renames.
	OldPath string
	Change  FileChange
	Added   int
	Deleted int
	Binary  bool
	Large   bool
	// Untracked files are new and not yet known to git.
	Untracked bool
}

// DiffStat is a worktree's change against its base commit.
type DiffStat struct {
	Base    string
	Files   []FileStat
	Added   int
	Deleted int
}

// DiffLineKind says which side of a diff a line belongs to.
type DiffLineKind uint8

// Diff line kinds.
const (
	LineContext DiffLineKind = iota
	LineAdded
	LineDeleted
)

var diffLineKinds = enum.New[DiffLineKind]("diff line kind", "context", "added", "deleted")

func (k DiffLineKind) String() string { return diffLineKinds.Name(k) }

// DiffLine is one line of a hunk with its line numbers; Old is zero for
// an added line and New for a deleted one.
type DiffLine struct {
	Kind DiffLineKind
	Old  int
	New  int
	Text string
}

// Hunk is one block of a unified diff.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int
	// Section is the enclosing function or heading git names after @@.
	Section string
	Lines   []DiffLine
}

// FileDiff is one file's full diff.
type FileDiff struct {
	FileStat
	Hunks []Hunk
}

// DiffUpdated reports a worktree's refreshed diff stats.
type DiffUpdated struct {
	Meta
	Worktree WorktreeID
	Stat     DiffStat
}

func (DiffUpdated) isEvent() {}
