package policy

import "errors"

// This admission applies only to the installed fixed Workbench backend. It
// never enables Make in StartWithOptions' ordinary native execution path.
func (p *Policy) DecideIsolatedProjectTest(command string, args []string, workdir string) (CommandDecision, error) {
	profile, err := p.ProfileForWorkdir(workdir)
	d := CommandDecision{Class: ClassPrivileged, Profile: profile}
	if err != nil {
		return d, err
	}
	if (command != "make" && command != "/usr/bin/make") || len(args) != 1 || args[0] != "test" {
		return d, errors.New("fixed isolated Make test required")
	}
	if _, denied := p.DeniedCommands["make"]; denied {
		return d, errors.New("Make explicitly denied")
	}
	if profile != ProfileOperator || !p.AllowedCommandClasses[ClassMutating] || !p.Profiles[profile].AllowedCommandClasses[ClassMutating] {
		return d, errors.New("isolated project tests require operator mutation scope")
	}
	d.Allowed, d.Reason = true, "fixed isolated project test"
	return d, nil
}
