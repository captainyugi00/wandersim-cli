package config

// ResolveDir returns the environments' root: a relative path is joined
// to stateDir, "~" expands against home.
func (b Bootstrap) ResolveDir(home, stateDir string) string { return underState(b.Dir, home, stateDir) }

// ResolveInstallDir returns where installed obscura releases go: a
// relative path is joined to stateDir, "~" expands against home.
func (b Browser) ResolveInstallDir(home, stateDir string) string {
	return underState(b.InstallDir, home, stateDir)
}

func (b Bootstrap) validate(v *validator) {
	v.nonEmpty("transport.bootstrap.dir", b.Dir)
	v.nonEmpty("transport.bootstrap.min_python", b.MinPython)
	v.nonEmpty("transport.bootstrap.uv_python", b.UVPython)
	v.nonEmpty("transport.bootstrap.package", b.Package)
	v.positiveDur("transport.bootstrap.probe_timeout", b.ProbeTimeout)
	v.positiveDur("transport.bootstrap.install_timeout", b.InstallTimeout)
	for _, c := range b.Candidates {
		v.nonEmpty("transport.bootstrap.candidates", c)
	}
}
