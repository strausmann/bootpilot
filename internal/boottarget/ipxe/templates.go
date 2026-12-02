// SPDX-License-Identifier: AGPL-3.0-or-later

package ipxe

import "text/template"

// The templates only ever receive values that were checked or cleaned in ipxe.go. Nothing in
// them is quoted: an iPXE script has no quoting that would make an unchecked value safe, so
// the safety lies in the allowlists, not in the template.
//
// The one variable reference, ${bp_target}, is the menu selection and is fixed text.

// header is the first part of every script.
const headerText = `#!ipxe
echo Bootpilot - {{.Title}}
echo MAC {{.MAC}}
`

// restrictedText is the answer for a machine that must not install: no menu, no choice, only
// the local boot.
const restrictedText = `echo Restricted, starting from the local disk
exit {{.Exit}}
`

// knownText is the menu for a known machine. The local branch comes last so that the exit
// statement is the last line of the script.
const knownText = `menu Bootpilot - {{.Title}}
item --key l local Boot from local disk
{{- if .Install}}
item --key i install Install the operating system
{{- end}}
item --key s shell iPXE shell
choose --timeout {{.TimeoutMS}} --default {{.Default}} bp_target || goto local
goto ${bp_target}
{{- if .Install}}
:install
{{- if .Confirm}}
prompt --key y --timeout 20000 Press y within 20 seconds to confirm the installation || goto local
{{- end}}
chain {{.InstallURL}} || goto local
goto local
{{- end}}
:shell
shell
goto local
:local
exit {{.Exit}}
`

// installText is the answer for one installation. After :fail the fallback menu follows.
const installText = `#!ipxe
{{- range .Notice}}
echo {{.}}
{{- end}}
kernel {{.Kernel}} || goto fail
initrd {{.Initrd}} || goto fail
shim {{.Shim}} || goto fail
boot || goto fail
:fail
imgfree || echo Could not release the loaded images
echo The installation could not start, back to the menu
`

var (
	headerTmpl     = template.Must(template.New("header").Parse(headerText))
	restrictedTmpl = template.Must(template.New("restricted").Parse(restrictedText))
	knownTmpl      = template.Must(template.New("known").Parse(knownText))
	installTmpl    = template.Must(template.New("install").Parse(installText))
)
