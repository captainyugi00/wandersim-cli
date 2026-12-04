# Environment

- OS: {{.OS}}/{{.Arch}}
- Shell: the `shell` tool runs `{{.Shell}}` ({{.ShellName}}).{{with .Syntax}} {{.}}{{end}}
- Workspace: {{.Workspace}}
- Git: {{if not .Git.Repo}}not a git repository{{else}}{{if .Git.Branch}}branch {{.Git.Branch}}{{else if .Git.Detached}}detached HEAD{{else}}a repository{{end}}{{if .Git.Known}}, {{if .Git.Dirty}}uncommitted changes{{else}}clean{{end}}{{end}}{{end}}
- Date: {{.Today.Format "2006-01-02"}}
- Model: {{.Model}}
