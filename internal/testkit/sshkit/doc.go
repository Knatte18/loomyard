// Package sshkit writes the ssh program a test runs in place of the machine's own,
// so no test reads the running user's ssh config or reaches their agent.
//
// ssh finds that config through the password database, whatever HOME says.
// The kit starts no process: its caller looks the installed ssh up.
package sshkit
