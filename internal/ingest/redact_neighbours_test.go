package ingest

//go:generate go run redact_baseline_gen.go

import (
	"encoding/json"
	"math/rand"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The rules lean on each other: a key rule that reaches one character further can eat
// the name or the scheme that a later rule needs, and text that was hidden shows again.
// Hand-written cases did not find that in three attempts to widen the rules (2026-12-29).
// These tests build secrets with random neighbours, run today's rules and the baseline
// copy (redact_baseline_oracle_test.go) over them, and fail when a made-up secret value
// shows more of itself under today's rules. They say nothing about text that is hidden
// without need.

// A template is literal text with places for fresh random values: §n is n letters and
// digits, ¤n is n base64 characters, ¶n is n capitals and digits, ¢n is n letters,
// digits, hyphens, underscores and dots. Every value is a
// witness: what the baseline hides of it, today's rules must hide too.
func expandWitnesses(r *rand.Rand, tmpl string, witnesses *[]string) string {
	const alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	sets := map[rune]string{'§': alnum, '¤': alnum + "+/", '¶': alnum[26:], '¢': alnum + "-_."}
	var out strings.Builder
	rs := []rune(tmpl)
	for i := 0; i < len(rs); i++ {
		set, ok := sets[rs[i]]
		if !ok {
			out.WriteRune(rs[i])
			continue
		}
		n := 0
		for i+1 < len(rs) && rs[i+1] >= '0' && rs[i+1] <= '9' {
			i++
			n = n*10 + int(rs[i]-'0')
		}
		w := make([]byte, n)
		for j := range w {
			w[j] = set[r.Intn(len(set))]
		}
		*witnesses = append(*witnesses, string(w))
		out.Write(w)
	}
	return out.String()
}

// shown counts the places of w from which five characters in a row are still in out.
func shown(out, w string) int {
	n := 0
	for i := 0; i+5 <= len(w); i++ {
		if strings.Contains(out, w[i:i+5]) {
			n++
		}
	}
	return n
}

var neighbourSecrets = []string{
	// tokens with a known prefix, alone and with a tail after an underscore
	"ghp_§36", "ghp_§36_§8", "github_pat_§30", "glpat-§24", "npm_§36", "npm_§36_§8", "hf_§34", "xoxb-§24", "xoxb-§24_§8",
	"sk-§30", "sk_live_§24", "sk_live_§24_§8", "whsec_§24", "AKIA¶16", "AKIA¶16_§8", "AIza§35", "AIza§35_§8", "eyJ§12.§12.§12",
	// the other spellings each of those rules takes
	"gho_§36", "ghu_§36", "ghs_§36", "ghr_§36", "xoxp-§24", "xoxa-§12-§12", "xoxr-§24", "xoxs-§24", "rk_live_§24", "rk_test_§24", "pk_live_§24", "pk_test_§24", "sk_test_§24",
	"sk-ant-api03-¢40", "sk-proj-¢40", "x_sk-§30", "key_sk-ant-api03-¢40", "key_sk-proj-¢40", "glpat-¢24", "github_pat_§11_§40", "AIza¢35", "eyJ¢12.¢12.¢12", "whsec_¤24", "AKIA¶16password=§8",
	// headers
	"Bearer §24", "Bearer ¤22==", "Authorization: Bearer §24", "Authorization: Bearer sk_live_§16_§8", "Authorization: token ghp_§36_§8",
	"Authorization: Basic ¤22==", "Authorization: token §24", "Bearer ¢24", "Authorization: token ¢24", "Proxy-Authorization: Basic ¤22==", "Proxy-Authorization: token §24", "Proxy-Authorization: Bearer §24", "Cookie: session=§16", "Set-Cookie: sid=§16; Path=/",
	// KEY=value in its spellings
	"password=§10", "password: §10", `password="§10"`, "secret = '§10'", "API_KEY=§12", "token:§12", "PASSPHRASE=§12",
	"DB_PASS=§10", "DB_PASS: §10", `SMTP_PASS="§10"`, "MY_DB_PWD=§10", "MONGODB_PASS=§10", "databasePassword=§10", "FIRST_PASS=§10", "HOST=§10",
	"API-KEY: §12", "APIKEY=§12", "ACCESS-KEY=§16", "PRIVATEKEY=§16", "PASSWD=§10", "AWS_ACCESS_KEY=§16", "PRIVATE_KEY: §16", "CREDENTIAL=§12", "client-secret=¢12", "MYSQL_PWD=§10", "REDIS_PASS=§10", "ADMIN_PASS=§10",
	"ROOT_PWD=§10", "USER_PASS=§10", "MAIL_PASS=§10", "FTP_PASS=§10", "SSH_PASS=§10", "LDAP_PWD=§10", "PG_PASS=§10", "POSTGRES_PWD=§10",
	// keys that only the walk over JSON knows
	`{"authorization":"§16"}`, `{"proxyAuthorization":"§16"}`, `{"cookie":"§16"}`, `{"setCookie":"§16"}`, `{"dsn":"§16"}`, `{"connectionString":"§16"}`,
	`{"passphrase":"§12"}`, `{"passwd":"§10"}`, `{"secretKey":"§12"}`, `{"connStr":"§16"}`, `{"apiKey":"§12"}`,
	`{"credentials":"§12"}`, `{"privateKey":"§16"}`, `{"accessKey":"§16"}`, `{"authToken":"§12"}`, `{"dbPass":"§10"}`, `{"smtp_pwd":"§10"}`,
	`"password":"§10"`, `"apiKey": "§12"`, `"note":"§10"`, `{"password":"§10"}`, `{"cmd":"§8","token":"§12"}`, `[{"secret":"§10"}]`,
	// connection strings and their pieces
	"postgres://app:§10@db.internal/x", "redis://:§10@cache:6379/0", "https://u:§6/§6@host/p", "mysql://root:§10@h/db?password=§10&x=1",
	// a marker inside the URL, which only the first of the two connection string rules reads past
	"postgres://app:§10@db.internal/x?password='§8'§10", "redis://u:§8@cache/0?token=\"§8\"/§10",
	"admin:§10@db.internal", "https://example.com/a?token=§12", "http://web:3000/a", "https://",
	"hooks.slack.com/services/T0123ABCD/B0123ABCD/§24", "https://hooks.slack.com/services/T0123ABCD/B0123ABCD/§24",
	// private keys, whole and cut
	"-----BEGIN PRIVATE KEY-----\n¤40\n¤40\n-----END PRIVATE KEY-----", "-----BEGIN RSA PRIVATE KEY-----\n¤40\n¤40",
	"¤40\n¤40\n-----END PRIVATE KEY-----", "-----BEGIN PGP PRIVATE KEY BLOCK-----\n\n¤40\n=¤4\n-----END PGP PRIVATE KEY BLOCK-----",
	// what earlier passes leave behind
	"[REDACTED:secret]", "[REDACTED:connstring]", "<private>§10</private>",
}

var neighbourGlue = []string{
	"", "", " ", " ", "\n", "\n", `\n`, `\n`, `\t`, `\r\n`, "_", "/", ";", ",", "&", "?", "=", ":", "@", "://", `"`, "'", `\"`, "`",
	"1", "x", "X", "é", "\x1b[32m", "\x1b[0m", "(", ")", "[", "]", "{", "}", " -H ", " echo ok", "printf \"", "export ", "# ",
}

// neighbourText joins two to five secrets with glue, and now and then drops one more
// secret into the middle of what is there.
func neighbourText(r *rand.Rand, witnesses *[]string) string {
	var b strings.Builder
	b.WriteString(neighbourGlue[r.Intn(len(neighbourGlue))])
	for n := 2 + r.Intn(4); n > 0; n-- {
		b.WriteString(expandWitnesses(r, neighbourSecrets[r.Intn(len(neighbourSecrets))], witnesses))
		b.WriteString(neighbourGlue[r.Intn(len(neighbourGlue))])
	}
	s := b.String()
	if r.Intn(4) == 0 {
		at := r.Intn(len(s) + 1)
		for at > 0 && at < len(s) && s[at]&0xC0 == 0x80 {
			at-- // not inside a multi-byte character
		}
		s = s[:at] + expandWitnesses(r, neighbourSecrets[r.Intn(len(neighbourSecrets))], witnesses) + s[at:]
	}
	return s
}

// The ways text meets the rules: the bare patterns, the string walk that also reads
// JSON, a stored line, and each of them again on text that was redacted once (an
// export of indexed text, with the same rules or with rules that have grown since).
var neighbourPaths = []struct {
	name       string
	now, older func(string) string
}{
	{"Redact", Redact, baseOracleRedact},
	{"redactString", redactString, baseOracleRedactString},
	{"redactJSON", func(s string) string { return string(redactJSON([]byte(s))) }, func(s string) string { return string(baseOracleRedactJSON([]byte(s))) }},
	{"redactString twice", func(s string) string { return redactString(redactString(s)) }, func(s string) string { return baseOracleRedactString(baseOracleRedactString(s)) }},
	{"redactString over the baseline's output", func(s string) string { return redactString(baseOracleRedactString(s)) }, func(s string) string { return baseOracleRedactString(baseOracleRedactString(s)) }},
	{"redactString over redactJSON", func(s string) string { return redactString(string(redactJSON([]byte(s)))) }, func(s string) string {
		return baseOracleRedactString(string(baseOracleRedactJSON([]byte(s))))
	}},
	{"Redact twice", func(s string) string { return Redact(Redact(s)) }, func(s string) string { return baseOracleRedact(baseOracleRedact(s)) }},
}

// showsMore reports the first path on which a witness shows more under today's rules.
func showsMore(in string, witnesses []string) (path, older, now, witness string) {
	for _, p := range neighbourPaths {
		older, now := p.older(in), p.now(in)
		if older == now {
			continue
		}
		for _, w := range witnesses {
			if shown(now, w) > shown(older, w) {
				return p.name, older, now, w
			}
		}
	}
	return "", "", "", ""
}

// neighbourRound is round i of the generated texts: neighbours, wrapped in one of the
// four ways such text reaches the index.
func neighbourRound(r *rand.Rand, i int) (in string, witnesses []string) {
	in = neighbourText(r, &witnesses)
	switch i % 4 {
	case 1: // as a value in a stored line
		line, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]any{"content": in}})
		in = string(line)
	case 2: // as tool input next to a structured secret
		line, _ := json.Marshal(map[string]any{"cmd": in, "password": expandWitnesses(r, "§12", &witnesses)})
		in = "result: " + string(line) + " done"
	case 3: // as a JSON string inside prose, the way a quoted command arrives
		quoted, _ := json.Marshal(in)
		in = "ran " + string(quoted)
	}
	return in, witnesses
}

const neighbourSeed = 20261229

func TestRedactNeighboursKeepWhatTheBaselineHides(t *testing.T) {
	// The three attempts of 2026-12-29 first fail in rounds 4, 282 and 282 of this list of
	// templates; the numbers move whenever the list does.
	rounds := 4000
	if testing.Short() || raceDetector {
		rounds = 400 // CI runs the full count in a step of its own, without the race detector
	}
	if v, set := os.LookupEnv("CLIO_REDACT_NEIGHBOUR_ROUNDS"); set { // a longer run before the baseline is taken again
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			t.Fatalf("CLIO_REDACT_NEIGHBOUR_ROUNDS=%q: want a count above zero", v)
		}
		rounds = n
	}
	r := rand.New(rand.NewSource(neighbourSeed))
	failures, hidden := 0, 0
	for i := 0; i < rounds && failures < 8; i++ {
		in, witnesses := neighbourRound(r, i)
		for _, w := range witnesses {
			if !strings.Contains(baseOracleRedactString(in), w) {
				hidden++
				break
			}
		}
		if path, older, now, w := showsMore(in, witnesses); path != "" {
			failures++
			t.Errorf("round %d, %s: %q shows more than under the baseline\n input    %q\n baseline %q\n today    %q", i, path, w, in, older, now)
		}
	}
	if failures == 0 && hidden < rounds*9/10 {
		t.Errorf("the baseline hid a witness in only %d of %d rounds: it is not a copy of working rules", hidden, rounds)
	}
}

// The comparison is only worth something if it fails when the rules hide less, and
// only as far as the generated texts reach every rule. Take each rule away in turn,
// then each of the three ways a JSON key counts as a secret: every time, some witness
// must show more than it does under the rules as they stand. This compares today's
// rules with themselves, not with the baseline, so a rule that is new today is held
// to it as well.
func TestRedactNeighboursReachEveryRule(t *testing.T) {
	if testing.Short() || raceDetector {
		t.Skip("too slow here; CI runs it in the step without the race detector")
	}
	paths := []func(string) string{
		Redact, redactString,
		func(s string) string { return string(redactJSON([]byte(s))) },
		func(s string) string { return redactString(redactString(s)) },
		func(s string) string { return redactString(string(redactJSON([]byte(s)))) },
	}
	type round struct {
		in        string
		witnesses []string
		whole     []string // what each path gives under all the rules
	}
	r := rand.New(rand.NewSource(neighbourSeed))
	rounds := make([]round, 400)
	for i := range rounds {
		rounds[i].in, rounds[i].witnesses = neighbourRound(r, i)
		for _, p := range paths {
			rounds[i].whole = append(rounds[i].whole, p(rounds[i].in))
		}
	}
	showsMoreNow := func() bool {
		for _, rd := range rounds {
			for k, p := range paths {
				now := p(rd.in)
				if now == rd.whole[k] {
					continue
				}
				for _, w := range rd.witnesses {
					if shown(now, w) > shown(rd.whole[k], w) {
						return true
					}
				}
			}
		}
		return false
	}
	if showsMoreNow() {
		t.Fatal("the same rules gave two different results")
	}

	all := redactRules
	defer func() { redactRules = all }()
	for i := range all {
		redactRules = append(append([]redactRule{}, all[:i]...), all[i+1:]...)
		if !showsMoreNow() {
			t.Errorf("without rule %d (%s -> %s) no witness shows more in %d rounds: no template in neighbourSecrets reaches the rule, or another rule hides the same text", i, all[i].re, all[i].repl, len(rounds))
		}
	}
	redactRules = all

	never := regexp.MustCompile(`^\b$never`)
	keyRe, suffixRe, exact := secretKeyRe, credentialSuffixRe, secretKeyExact
	defer func() { secretKeyRe, credentialSuffixRe, secretKeyExact = keyRe, suffixRe, exact }()
	for _, gone := range []struct {
		name string
		take func()
	}{
		{"secretKeyRe", func() { secretKeyRe = never }},
		{"credentialSuffixRe", func() { credentialSuffixRe = never }},
		{"secretKeyExact", func() { secretKeyExact = map[string]bool{} }},
	} {
		gone.take()
		if !showsMoreNow() {
			t.Errorf("without %s no witness shows more in %d rounds: no JSON template in neighbourSecrets has such a key", gone.name, len(rounds))
		}
		secretKeyRe, credentialSuffixRe, secretKeyExact = keyRe, suffixRe, exact
	}
}

// The texts on which the three attempts of 2026-12-29 showed more than main did.
func TestRedactNeighboursFoundByReview(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, tmpl := range []string{
		"Authorization: Bearer sk_live_§12_§10",
		"Authorization: token ghp_§36_§10",
		"Bearer xoxb-§20_§10",
		"-----BEGIN PRIVATE KEY-----\ndatabasePassword=§8",
		"Bearer §12/password=§8",
		"Bearer §12/https://u:§8@h",
		"1http://web:3000/a,postgres://u:§3/§6@h/db",
		"https://app:§7DB_PASS=§7@db.internal/x",
		`\nhttps://hooks.slack.com/services/T0123ABCD/B0123ABCD/§24\nadmin:§9@db.internal`,
		"xhttps://hooks.slack.com/services/T0123ABCD/B0123ABCD/§24:§6@host",
		"postgres://app:§7hooks.slack.com/services/T0123ABCD/B0123ABCD/§24@db.internal/x",
		"{\"key\":\"-----BEGIN PRIVATE KEY-----\n¤40\n-----END PRIVATE KEY-----\",\"cmd\":\"x\\\\nDB_PASS=§9\",\"password\":\"§12\"}",
		`{"cmd":"postgres://u:§4\nDB_PASS=§8@§6@db.internal/x","password":"§12"}`,
	} {
		var witnesses []string
		in := expandWitnesses(r, tmpl, &witnesses)
		if path, older, now, w := showsMore(in, witnesses); path != "" {
			t.Errorf("%s: %q shows more than under the baseline\n input    %q\n baseline %q\n today    %q", path, w, in, older, now)
		}
	}
}
