package sandbox

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// The profile for sandbox-exec of macOS, for the commands of an agent. It is made on every system, so that its tests run everywhere.
//
// Which services, settings and devices programs need was taken from two open source sandboxes, both under the Apache License 2.0:
// Codex of OpenAI (codex-rs/sandboxing/src/seatbelt_base_policy.sbpl and seatbelt_network_policy.sbpl) and sandbox-runtime of
// Anthropic (src/sandbox/macos-sandbox-utils.ts). Both take part of that from Chrome. The rules for files, the network and other
// programs are our own. Different from both: the Keychain (com.apple.SecurityServer, com.apple.securityd.xpc) is closed, because
// the login of an agent can be in it. Different from sandbox-runtime: Launch Services are closed.
const seatbeltBase = `(version 1)
(deny default)

(allow process-exec)
(allow process-fork)
(allow signal (target same-sandbox))
(allow process-info* (target same-sandbox))
(allow mach-priv-task-port (target same-sandbox))
(allow user-preference-read)
(allow pseudo-tty)
(allow ipc-posix-sem)
(allow ipc-posix-shm)
(allow iokit-get-properties)
(allow iokit-open
  (iokit-registry-entry-class "IOSurfaceRootUserClient")
  (iokit-registry-entry-class "RootDomainUserClient")
  (iokit-user-client-class "IOSurfaceSendRight"))
(allow system-socket (require-all (socket-domain AF_SYSTEM) (socket-protocol 2)))

; kern.procargs2 isn't here: it has the variables of other programs, such as the agent
(allow sysctl-read
  (sysctl-name-prefix "hw.")
  (sysctl-name-prefix "machdep.cpu.")
  (sysctl-name-prefix "net.routetable")
  (sysctl-name-prefix "kern.proc.pgrp.")
  (sysctl-name-prefix "kern.proc.pid.")
  (sysctl-name "kern.argmax")
  (sysctl-name "kern.bootargs")
  (sysctl-name "kern.hostname")
  (sysctl-name "kern.maxfiles")
  (sysctl-name "kern.maxfilesperproc")
  (sysctl-name "kern.maxproc")
  (sysctl-name "kern.ngroups")
  (sysctl-name "kern.osproductversion")
  (sysctl-name "kern.osrelease")
  (sysctl-name "kern.ostype")
  (sysctl-name "kern.osvariant_status")
  (sysctl-name "kern.osversion")
  (sysctl-name "kern.secure_kernel")
  (sysctl-name "kern.sysv.semmns")
  (sysctl-name "kern.tcsm_available")
  (sysctl-name "kern.tcsm_enable")
  (sysctl-name "kern.usrstack64")
  (sysctl-name "kern.version")
  (sysctl-name "kern.willshutdown")
  (sysctl-name "machdep.ptrauth_enabled")
  (sysctl-name "security.mac.lockdown_mode_state")
  (sysctl-name "sysctl.proc_cputype")
  (sysctl-name "vm.loadavg"))
(allow sysctl-write (sysctl-name "kern.grade_cputype") (sysctl-name "kern.tcsm_enable"))

(allow mach-lookup
  (global-name "com.apple.FontObjectsServer")
  (global-name "com.apple.fonts")
  (global-name "com.apple.logd")
  (global-name "com.apple.system.logger")
  (global-name "com.apple.system.notification_center")
  (global-name "com.apple.system.opendirectoryd.libinfo")
  (global-name "com.apple.system.opendirectoryd.membership")
  (global-name "com.apple.bsd.dirhelper")
  (global-name "com.apple.PowerManagement.control"))

; A browser without a window talks to its own parts
(allow mach-register (global-name-prefix "org.chromium.") (global-name-prefix "com.google.chrome.for.testing."))
(allow mach-lookup (global-name-prefix "org.chromium.") (global-name-prefix "com.google.chrome.for.testing."))

(allow file-read-metadata)
(allow file-read* file-test-existence
  (literal "/")
  (subpath "/bin") (subpath "/sbin") (subpath "/usr") (subpath "/opt") (subpath "/System") (subpath "/Library") (subpath "/Applications")
  (subpath "/private/etc") (subpath "/private/var/db/dyld") (subpath "/private/var/db/timezone") (subpath "/private/var/select")
  (subpath "/dev"))
(allow file-write-data file-ioctl
  (literal "/dev/null") (literal "/dev/zero") (literal "/dev/random") (literal "/dev/urandom") (literal "/dev/tty") (literal "/dev/dtracehelper"))
(allow file-read* file-write* file-ioctl (literal "/dev/ptmx") (regex #"^/dev/ttys[0-9]+$"))
`

// What Metal needs: a connection to the driver, and the service that compiles for it. Safari and Chrome open the same for the part of them that draws. What sets
// the screens isn't in it.
const seatbeltGraphics = `
; The graphics card
(allow iokit-open
  (iokit-connection "IOAccelerator")
  (iokit-user-client-class "AGXDeviceUserClient")
  (iokit-user-client-class "IOAccelerationUserClient")
  (iokit-user-client-class "IOSurfaceRootUserClient"))
(allow mach-lookup
  (global-name "com.apple.MTLCompilerService")
  (xpc-service-name "com.apple.MTLCompilerService"))
`

// No other program is started or told something, such as the person's browser with an address that has data in it. The services
// come last, so that nothing above opens them. Denying the programs alone would do nothing: an agent can bring a copy.
const seatbeltOthers = `
(deny appleevent-send)
(deny lsopen)
(deny job-creation)
(deny mach-lookup
  (global-name "com.apple.coreservices.appleevents")
  (global-name "com.apple.coreservices.launchservicesd")
  (global-name "com.apple.CoreServices.coreservicesd")
  (global-name "com.apple.coreservices.quarantine-resolver")
  (global-name-prefix "com.apple.lsd.")
  (global-name "com.apple.pasteboard.1")
  (global-name "com.apple.windowserver.active")
  (global-name "com.apple.SecurityServer")
  (global-name "com.apple.securityd.xpc"))
(deny process-exec
  (literal "/usr/bin/open") (literal "/usr/bin/osascript") (literal "/usr/bin/automator") (literal "/usr/bin/shortcuts")
  (literal "/bin/launchctl") (literal "/usr/bin/security") (literal "/usr/bin/at") (literal "/usr/bin/crontab"))
`

type seatbelt struct {
	read, write []string // Files or folders
	keeps       []keep
	frozen      []string // Can't be renamed or removed
	internet    bool
	graphics    bool
	denied      int // A port of this computer, or 0
}

// keep closes names in folders, for writing. It doesn't matter whether something is there already.
type keep struct {
	// Names, and all that begins with one, also after a dot. Git writes to "config.lock" and renames that to "config", and other programs do the
	// same with names of their own. Who had such a file open would still have it open after that, as the real one.
	begin []string
	exact []string // Only this name, and what is in it
	dirs  []string
}

// What the system does with expressions was found out by trying, because nothing describes it:
//   - A string can have 1023 bytes. With a longer one it doesn't take the profile.
//   - "^(/a/b)/\.?(x)[^/]*(/|$)" doesn't match /a/b/x. So there is no "?" and no "*" here, and a dot is "[.]". The check at the start tries all that has a rule.
//   - It makes one automaton of all expressions, paths and names for one kind of access. That takes long with many, and it can only have 64 KB. Those with
//     a loop stay apart, so each gets a second condition with one. It is always true.
//   - All of it can have 512 KB when it is compiled, which is up to half as much again as its text. 1000 projects with 1000 worktrees have 313 KB of text.
const (
	longest  = 600
	always   = `(regex "^/.*")`
	mostText = 340_000
)

func (k keep) expressions() []string {
	begin, exact := []string{}, []string{}
	for _, name := range k.begin {
		if !slices.ContainsFunc(k.begin, func(n string) bool { return n != name && strings.HasPrefix(name, n) }) {
			begin = append(begin, anyCase(name))
		}
	}
	for _, name := range k.exact {
		exact = append(exact, anyCase(name)+"(/|$)")
	}
	if len(begin) > 0 {
		exact = append(exact, "[.]("+strings.Join(begin, "|")+")")
	}
	return under(k.dirs, "/("+strings.Join(append(begin, exact...), "|")+")")
}

// under gives expressions for what comes after any of these folders.
func under(dirs []string, end string) (list []string) {
	dirs = slices.Compact(slices.Sorted(slices.Values(dirs)))
	for len(dirs) > 0 {
		n, last := 1, together(dirs[:1], end)
		for ; n < len(dirs); n++ {
			next := together(dirs[:n+1], end)
			if len(quote(next)) > longest {
				break
			}
			last = next
		}
		list, dirs = append(list, last), dirs[n:]
	}
	return list
}

// together has what the folders have in common only once.
func together(dirs []string, end string) string {
	common := dirs[0]
	for _, dir := range dirs {
		for !strings.HasPrefix(dir, common) || dir == common {
			common = common[:strings.LastIndex(strings.TrimSuffix(common, "/"), "/")+1]
		}
	}
	names := []string{}
	for _, dir := range dirs {
		names = append(names, asItIs(strings.TrimPrefix(dir, common)))
	}
	return "^" + asItIs(common) + "(" + strings.Join(names, "|") + ")" + end
}

// asItIs matches a text as it is.
func asItIs(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case strings.ContainsRune(".+*?()|{}$", r):
			b.WriteString("[" + string(r) + "]")
		case strings.ContainsRune(`[]\^`, r):
			b.WriteString(`\` + string(r))
		default:
			b.WriteString(string(r))
		}
	}
	return b.String()
}

// anyCase matches a name. The disks of a Mac take .MCP.json for .mcp.json, and for a file that isn't there yet the
// system only has the name as it was given. Of the folder that it is in, it has the real one.
func anyCase(name string) string {
	var b strings.Builder
	for _, r := range name {
		if low, up := unicode.ToLower(r), unicode.ToUpper(r); low != up {
			b.WriteString("[" + string(low) + string(up) + "]")
		} else {
			b.WriteString(asItIs(string(r)))
		}
	}
	return b.String()
}

func quote(p string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p) + `"`
}

func (s seatbelt) String() string {
	var b strings.Builder
	rule := func(what, how string, paths []string) {
		if len(paths) == 0 {
			return
		}
		fmt.Fprintf(&b, "(%s", what)
		for _, p := range paths {
			fmt.Fprintf(&b, "\n  (%s %s)", how, quote(p))
		}
		b.WriteString(")\n")
	}
	b.WriteString(seatbeltBase)
	b.WriteString("\n; Files\n")
	rule("allow file-read* file-test-existence", "subpath", append(append([]string{}, s.read...), s.write...))
	rule("allow file-write*", "subpath", s.write)
	apart := func(what string, expressions []string) {
		for _, e := range expressions {
			fmt.Fprintf(&b, "(deny %s (require-all (regex %s) %s))\n", what, quote(e), always)
		}
	}
	apart("file-write-unlink", under(s.frozen, "$"))
	for _, k := range s.keeps {
		apart("file-write*", k.expressions())
	}

	b.WriteString("\n; Network. For the system, 0.0.0.0 is localhost too, and it takes no other address here: such a server is open to the local network\n")
	b.WriteString("(allow network-bind network-inbound (local ip \"localhost:*\"))\n(allow network-outbound (remote ip \"localhost:*\"))\n")
	for _, p := range s.write {
		fmt.Fprintf(&b, "(allow network-bind network-inbound (local unix-socket (subpath %s)))\n(allow network-outbound (remote unix-socket (subpath %s)))\n", quote(p), quote(p))
	}
	if s.internet {
		// Not all of network-outbound: that would open sockets such as those of Docker and the SSH agent too
		b.WriteString(`(allow network-outbound (remote ip "*:*"))
(allow network-bind (local udp "*:*"))
(allow network-outbound (literal "/private/var/run/mDNSResponder"))
(allow mach-lookup
  (global-name "com.apple.networkd")
  (global-name "com.apple.ocspd")
  (global-name "com.apple.trustd.agent")
  (global-name "com.apple.TrustEvaluationAgent")
  (global-name "com.apple.SystemConfiguration.DNSConfiguration")
  (global-name "com.apple.SystemConfiguration.configd"))
`)
	}
	if s.denied > 0 {
		fmt.Fprintf(&b, "(deny network-outbound (remote ip \"localhost:%d\"))\n", s.denied)
	}
	if s.graphics {
		b.WriteString(seatbeltGraphics)
	}
	b.WriteString(seatbeltOthers)
	return b.String()
}

// above lists the folders between a path and the folder that it is in, and the path: renaming one of them would move it.
func above(p, folder string) (list []string) {
	for ; p != folder && within(p, folder); p = filepath.Dir(p) {
		list = append(list, p)
	}
	return list
}
