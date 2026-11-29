package policy

import (
	"strings"

	"mvdan.cc/sh/v3/shell"
)

// sshFamily are programs whose -i flag names an identity (private key) used
// to authenticate, not a file the command reads out or copies.
var sshFamily = map[string]bool{"ssh": true, "scp": true, "sftp": true}

// credentialArgs finds arguments that only name a credential: `-i key`,
// `-ikey` and `-o IdentityFile=key` for the ssh family, and the transport
// of `rsync -e "ssh -i key"`. It returns the indexes of args to leave out
// of the command's copied or read paths, and the credential paths.
// Copying a key itself (`scp key.pem host:`) is still a copy.
func credentialArgs(prog string, args []Arg) (skip map[int]bool, creds []string) {
	skip = map[int]bool{}
	identity := func(v string) {
		if v != "" {
			creds = append(creds, v)
		}
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !a.exact() {
			continue
		}
		v := a.Value
		switch {
		case sshFamily[prog] && v == "-i" && i+1 < len(args) && args[i+1].exact():
			skip[i+1] = true
			identity(args[i+1].Value)
			i++
		case sshFamily[prog] && strings.HasPrefix(v, "-i") && len(v) > 2 && !strings.HasPrefix(v, "--"):
			skip[i] = true
			identity(v[2:])
		case sshFamily[prog] && v == "-o" && i+1 < len(args) && args[i+1].exact():
			if key, ok := identityOption(args[i+1].Value); ok {
				skip[i+1] = true
				identity(key)
				i++
			}
		case prog == "rsync" && (v == "-e" || v == "--rsh") && i+1 < len(args) && args[i+1].exact():
			if keys, ok := rshIdentities(args[i+1].Value); ok {
				skip[i+1] = true
				creds = append(creds, keys...)
				i++
			}
		case prog == "rsync" && strings.HasPrefix(v, "--rsh="):
			if keys, ok := rshIdentities(strings.TrimPrefix(v, "--rsh=")); ok {
				skip[i] = true
				creds = append(creds, keys...)
			}
		}
	}
	return skip, creds
}

func identityOption(v string) (string, bool) {
	k, val, ok := strings.Cut(v, "=")
	if !ok {
		k, val, ok = strings.Cut(v, " ")
	}
	return strings.TrimSpace(val), ok && strings.EqualFold(strings.TrimSpace(k), "IdentityFile")
}

// rshIdentities parses an rsync transport such as "ssh -i key -p 22". It
// only accepts a plain ssh invocation; anything else stays a normal path.
func rshIdentities(rsh string) ([]string, bool) {
	words, err := shell.Fields(rsh, func(string) string { return "" })
	if err != nil || len(words) == 0 || programName(words[0]) != "ssh" {
		return nil, false
	}
	argv := make([]Arg, len(words)-1)
	for i, w := range words[1:] {
		argv[i] = Arg{Value: w, Literal: true}
	}
	_, creds := credentialArgs("ssh", argv)
	return creds, true
}
