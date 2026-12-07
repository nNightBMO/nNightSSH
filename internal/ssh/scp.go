package ssh

// scp.go wraps the system scp binary with streaming progress output.

// SCP runs scp with the given argument list, streaming every output line
// (including the progress meter) through emit. The first argument must be
// the tool name ("scp").
func SCP(emit func(string), args ...string) error {
	if err := Require("scp"); err != nil {
		return err
	}
	return ExecStream(emit, args...)
}
