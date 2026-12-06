package templates

import (
	"regexp"
	"strings"
)

// Redacted replaces every masked secret.
const Redacted = "<redacted>"

type compiledFilter struct {
	dropLines []*regexp.Regexp
	dropUntil *regexp.Regexp
	dropAfter *regexp.Regexp
	replace   *regexp.Regexp
	with      string
	mask      []*regexp.Regexp
}

// secretPresets are maintained masking rules per configuration dialect. Each
// pattern replaces only its "secret" group, so the surrounding line stays
// readable and diffs still show which setting changed.
var secretPresets = map[string][]string{
	// IOS, IOS-XE, IOS-XR, NX-OS and EOS share most syntax.
	"cisco": {
		`(?m)^\s*enable (?:secret|password)(?: level \d+)?(?: \d+| sha512)? (?P<secret>\S+)`,
		`(?m)^\s*username \S+(?: privilege \d+)?(?: role \S+)?(?: algorithm-type \S+)? (?:secret|password)(?: \d+| sha512)? (?P<secret>\S+)`,
		`(?m)^\s*snmp-server community (?P<secret>\S+)`,
		`(?m)^\s*snmp-server host \S+(?: (?:informs|traps|version \S+))* (?P<secret>\S+)`,
		`(?m)^\s*snmp-server user \S+ \S+(?: \S+)*? auth \S+ (?P<secret>\S+)`,
		`(?m)^\s*(?:tacacs-server|radius-server)(?: host \S+)?(?: .*?)? key(?: \d+)? (?P<secret>\S+)`,
		`(?m)^\s+(?:server-private \S+ )?key(?: \d+)? (?P<secret>\S+)\s*$`,
		`(?m)^\s*(?:ip ospf )?message-digest-key \d+ md5(?: \d+)? (?P<secret>\S+)`,
		`(?m)^\s*(?:ip ospf |isis )?authentication-key(?: \d+)? (?P<secret>\S+)`,
		`(?m)^\s*neighbor \S+ password(?: \d+)? (?P<secret>\S+)`,
		`(?m)^\s*crypto isakmp key(?: \d+)? (?P<secret>\S+)`,
		`(?m)^\s*(?:pre-shared-key|key-string)(?: (?:local|remote|address \S+))?(?: \d+)? (?P<secret>\S+)`,
		`(?m)^\s*password(?: \d+)? (?P<secret>\S+)`,
		`(?m)^\s*wpa-psk ascii(?: \d+)? (?P<secret>\S+)`,
		`(?m)^\s*ntp authentication-key \d+ md5 (?P<secret>\S+)`,
	},
	// Junos, in either curly-brace or "display set" form.
	"junos": {
		`(?m)(?:encrypted-password|authentication-key|secret|simple-password|pre-shared-key (?:ascii-text|hexadecimal)|key) "?(?P<secret>[^";\s]+)"?`,
		`(?m)^\s*(?:set snmp )?community "?(?P<secret>[^";\s{]+)"?`,
	},
	// PAN-OS "show config running" (brace format).
	"panos": {
		`(?m)(?:^|\s)(?:phash|password-hash|secret|pre-shared-key|key|authentication-password|privacy-password|auth-password|priv-password|bind-password|community|api-key)\s+"?(?P<secret>[^";\s]+)"?;`,
	},
	// FortiOS "show": ENC values, passwords and private keys.
	"fortios": {
		`(?s)set private-key "(?P<secret>-----BEGIN[^"]*)"`,
		`(?m)^\s*set [\w-]*(?:passw(?:or)?d|psksecret|secret|passphrase|history[01])[\w-]* (?:ENC )?"?(?P<secret>[^"\s]+)"?`,
		`(?m)^\s*set (?:[\w-]+-)?key (?:ENC )?"?(?P<secret>[^"\s]+)"?`,
	},
	// AOS-CX: ciphertext and plaintext secrets.
	"aoscx": {
		`(?m)\b(?:password|key|secret|psk|auth-pass|priv-pass)(?: \w+)? (?:ciphertext|plaintext) (?P<secret>\S+)`,
		`(?m)^\s*snmp-server community (?P<secret>\S+)`,
	},
	// F5 tmsh: values follow the property name on their own line.
	"f5": {
		`(?m)^\s*(?:passphrase|password|encrypted-password|secret|community-name|auth-password(?:-encrypted)?|privacy-password(?:-encrypted)?|bind-pw|private-key) (?P<secret>\S+)\s*$`,
	},
	// Check Point Gaia clish.
	"gaia": {
		`(?m)(?:password-hash|expert-password-hash|auth-pass-phrase(?:-hashed)?|privacy-pass-phrase(?:-hashed)?|shared-secret|secret) (?P<secret>\S+)`,
		`(?m)^set snmp community (?P<secret>\S+)`,
	},
	// ExtremeXOS.
	"exos": {
		`(?m)\b(?:encrypted|shared-secret(?: encrypted)?|community(?: encrypted)?|authentication md5) "?(?P<secret>[^"\s]+)"?`,
	},
	// RouterOS /export (v7 hides most secrets already).
	"routeros": {
		`(?:password|secret|[\w-]*pre-shared-key|authentication-key|passphrase|private-key|psk)=(?P<secret>"[^"]*"|\S+)`,
	},
	// Configuration files on Linux hosts.
	"linux": {
		`(?m)^\s*(?:password|passwd|secret|psk|wpa-psk|key|pre-shared-key|auth-password)\s*[:= ]\s*"?(?P<secret>[^"\s]+)"?`,
	},
	// ASA and FTD.
	"asa": {
		`(?m)^\s*enable password (?P<secret>\S+)`,
		`(?m)^\s*passwd (?P<secret>\S+)`,
		`(?m)^\s*username \S+ password (?P<secret>\S+)`,
		`(?m)^\s*(?:ikev1 |ikev2 (?:local|remote)-authentication )?pre-shared-key (?P<secret>\S+)`,
		`(?m)^\s*snmp-server (?:community|host \S+ \S+ community) (?P<secret>\S+)`,
		`(?m)^\s*(?:aaa-server \S+ \(\S+\) host \S+\s+)?key (?P<secret>\S+)`,
	},
}

// applyFilters runs a command's filters over its output, in order.
func applyFilters(text string, filters []compiledFilter) string {
	for _, f := range filters {
		switch {
		case f.dropLines != nil:
			text = dropLines(text, f.dropLines)
		case f.dropUntil != nil:
			text = dropUntil(text, f.dropUntil)
		case f.dropAfter != nil:
			text = dropAfter(text, f.dropAfter)
		case f.replace != nil:
			text = f.replace.ReplaceAllString(text, f.with)
		case f.mask != nil:
			text = mask(text, f.mask)
		}
	}
	return text
}

func dropLines(text string, res []*regexp.Regexp) string {
	lines := strings.Split(text, "\n")
	out := lines[:0]
next:
	for _, l := range lines {
		for _, re := range res {
			if re.MatchString(l) {
				continue next
			}
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

func dropUntil(text string, re *regexp.Regexp) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if re.MatchString(l) {
			return strings.Join(lines[i:], "\n")
		}
	}
	return text // keep everything if the marker never appears; checks catch bad output
}

func dropAfter(text string, re *regexp.Regexp) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if re.MatchString(l) {
			return strings.Join(lines[:i+1], "\n")
		}
	}
	return text
}

func mask(text string, res []*regexp.Regexp) string {
	for _, re := range res {
		idx := re.SubexpIndex("secret")
		text = replaceGroup(text, re, idx)
	}
	return text
}

// replaceGroup replaces only submatch idx of every match with Redacted.
func replaceGroup(text string, re *regexp.Regexp, idx int) string {
	matches := re.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[2*idx], m[2*idx+1]
		if start < 0 || text[start:end] == Redacted {
			continue
		}
		b.WriteString(text[last:start])
		b.WriteString(Redacted)
		last = end
	}
	b.WriteString(text[last:])
	return b.String()
}
