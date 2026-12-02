// SPDX-License-Identifier: AGPL-3.0-or-later

package ubuntuautoinstall

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"text/template"

	"github.com/strausmann/bootpilot/internal/core"
	"github.com/strausmann/bootpilot/internal/provider"
)

//go:embed templates/user-data.tmpl
var userDataSrc string

//go:embed templates/pxe-first.sh
var pxeFirstScript string

var userDataTmpl = template.Must(template.New("user-data").Option("missingkey=error").Parse(userDataSrc))

// userData is the template input. Every field is already text that is safe in its place:
// *JSON fields are JSON strings (valid YAML scalars), *Block fields are static or JSON-built
// blocks with their indentation. The template does no escaping of its own.
type userData struct {
	StartedJSON, FailureJSON, HostnameJSON string
	LateBlock, KeysBlock                   string
}

// quote returns s as a JSON string. JSON strings are valid double-quoted YAML scalars, so a
// value placed this way cannot add keys, list items or comments.
func quote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return strings.TrimSuffix(b.String(), "\n")
}

func indent(s string, n int) string {
	pad := strings.Repeat(" ", n)
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = pad + l
		}
	}
	return strings.Join(lines, "\n")
}

// reportCmd is the shell command that reports event to Bootpilot. It retries with curl and,
// should curl be missing or give up, with a bounded wget loop. A failed report never fails
// the installation. All values were checked by check, so single quotes are enough.
func reportCmd(c checked, event string) string {
	form := "mac=" + c.mac + "&token=" + c.token + "&result=" + event
	return "( curl -fsS --retry 5 --retry-all-errors -X POST --max-time 10" +
		" -d 'mac=" + c.mac + "' -d 'token=" + c.token + "' -d 'result=" + event + "' '" + c.rep + "'" +
		" || { n=0; while [ \"$n\" -lt 5 ]; do wget -q -O /dev/null -T 10 --post-data '" + form + "' '" + c.rep + "'" +
		" && break; n=$((n+1)); sleep 2; done; } ) >/dev/null 2>&1 || true"
}

// finishCmd installs the script in the target and runs it there (efibootmgr exists only in the
// target system). Late commands run with check: a failing command aborts the installation and
// triggers error-commands. Wrapped in if/then/else, a non-zero exit of pxe-first.sh no longer
// aborts anything; the explicit branches make it produce a "failure" report instead, and only a
// script that put the network card first produces "success".
func finishCmd(c checked) string {
	return "if curtin in-target -- sh /root/pxe-first.sh; then " + reportCmd(c, provider.EventSuccess) +
		"; else " + reportCmd(c, provider.EventFailure) + "; fi"
}

// lateBlock returns the late-commands list items. The BootOrder fix is calibrated on Dell
// firmware, so it runs for physical devices only. Virtual machines have other boot entries and
// would report a good installation as failed; they report success directly. Any other kind is
// rejected by check, so the choice here is between exactly these two.
func lateBlock(m core.Machine, c checked) string {
	if m.Ref.Kind == core.KindVM {
		return "    - " + quote(reportCmd(c, provider.EventSuccess))
	}
	script := indent("cat > /target/root/pxe-first.sh <<'SH'\n"+strings.TrimSuffix(pxeFirstScript, "\n")+"\nSH", 6)
	return "    - |\n" + script + "\n    - " + quote(finishCmd(c))
}

func (in *Installer) keysBlock() (string, error) {
	lines := make([]string, 0, len(in.keys))
	for i, k := range in.keys {
		if !core.ValidSSHKey(k) {
			return "", invalid("SSH key %d is not a valid single-line public key", i+1)
		}
		lines = append(lines, "          - "+quote(k))
	}
	return strings.Join(lines, "\n"), nil
}

// Seed returns one NoCloud seed file for machine m: user-data, meta-data or vendor-data.
func (in *Installer) Seed(_ context.Context, m core.Machine, token string, env provider.InstallEnv, file string) ([]byte, error) {
	switch file {
	case "user-data", "meta-data", "vendor-data":
	default:
		return nil, provider.ErrUnknownSeedFile
	}
	c, err := check(m, token, env)
	if err != nil {
		return nil, err
	}
	switch file {
	case "meta-data":
		return []byte(fmt.Sprintf("instance-id: %s-%d\nlocal-hostname: %s\n", c.mac, m.StateSince.Unix(), c.hostname)), nil
	case "vendor-data":
		return []byte{}, nil
	}
	keys, err := in.keysBlock()
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err = userDataTmpl.Execute(&b, userData{
		StartedJSON:  quote(reportCmd(c, provider.EventStarted)),
		FailureJSON:  quote(reportCmd(c, provider.EventFailure)),
		HostnameJSON: quote(c.hostname),
		LateBlock:    lateBlock(m, c),
		KeysBlock:    keys,
	})
	if err != nil {
		return nil, fmt.Errorf("render user-data: %w", err)
	}
	return b.Bytes(), nil
}
