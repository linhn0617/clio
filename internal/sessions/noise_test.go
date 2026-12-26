package sessions

import "testing"

func TestNoiseCommand(t *testing.T) {
	for _, tc := range []struct {
		cmd   string
		noise bool
	}{
		// An output target in a temp directory does not make the work scratch.
		{"go test ./... 2>&1 | tee /tmp/out.log", false},
		{"make build > /tmp/log", false},
		{"make build >/tmp/log", false},
		{"make build >> /tmp/log 2>> /tmp/err", false},
		{"make build &> /tmp/log", false},
		{"make build >| /tmp/log", false},
		{"make 2>/var/folders/ab/T/err", false},
		{"make | tee -a /tmp/log /tmp/log2", false},
		{"make | tee /tmp/log && python3 /tmp/x.py", false},
		{"echo hi > /tmp/x", true},
		{`git commit -m "a > /tmp/x"`, false},
		{`grep -n "x>" /tmp/a`, true},
		{"make 2>&1", false},
		// Temp locations, with and without a trailing slash.
		{"go run /tmp/x.go", true},
		{"python3 /private/tmp/claude/s.py", true},
		{"git -C /tmp status", true},
		{"git -C /private/tmp status", true},
		{"du -sh /var/folders", true},
		{"du -sh /private/var/folders/ab", true},
		{"wc -l < /tmp/in", true},
		{"tool --out=/tmp/x", true},
		{"D=/tmp/x; make", false},
		{"D=/tmp/x; python3 $D/a.py", true},
		{"bash scratchpad/run.sh", true},
		{`python3 "/tmp/my dir/x.py"`, true},
		// Names that only look like temp.
		{"go test ./storage/tmp/...", false},
		{"go test /p/tmp/x_test.go", false},
		{"ls /tmpfiles && make", false},
		{"go test ./internal/scratchpad_test.go", false},
		{"grep -rn scratchpad internal", false},
		{"curl https://example.com/tmp/x", false},
		// Heredocs: the body is data.
		{"cat > notes.md <<'EOF'\nsee /tmp/x\nEOF", false},
		{"cat <<EOF > /tmp/x\nbody\nEOF", true},
		{"python3 <<'EOF'\nopen('/tmp/x')\nEOF", false},
		// A wait followed by real work is judged by the work.
		{"sleep 5 && make deploy", false},
		{"sleep 5; make deploy", false},
		{"sleep 5 && sleep 5 && gh run view", false},
		{"sleep 5; cat /tmp/out", true},
		{"sleep 5 && cat out.log", true},
		{"sleep 30", true},
		{"  sleep 30", true},
		{"FOO=1 sleep 2", true},
		{`A="b c" /bin/sleep 9`, true},
		// Lone looks around.
		{"cd /p", true},
		{"ls -la", true},
		{"  pwd", true},
		{"cat go.mod", true},
		{`echo "a; b > c"`, true},
		{"/bin/ls x", true},
		{`A="b c" B=2 cat x`, true},
		{"cd x && go test ./...", false},
		{"cat a | wc -l", false},
		{"ls; make build", false},
		{"cd x\nmake", false},
		{"FOO=1 go vet ./...", false},
		{"catalog sync", false},
		// Real work followed by reading its own log is kept.
		{"go test ./... > /tmp/out 2>&1; tail -20 /tmp/out", false},
		{"make build && cat /tmp/log", false},
		{"S=/tmp/s; go test ./... > $S/out; tail -20 $S/out", false},
		{"cd /tmp/x && git -C /p status", false},
		{"(cd /tmp/x && ls); make", false},
		{"cd /tmp/x && cd /p && make", false},
		{"echo 1.2 > VERSION && ls", false},
		{"echo x | tee config.yaml", false},
		// Every part is a wait, a look around or temp work.
		{"tail -20 /tmp/out", true},
		{"cat /tmp/x", true},
		{"sleep 5", true},
		{"ls", true},
		{"cd /tmp && ls", true},
		{"python3 /private/tmp/s/scratchpad/x.py", true},
		{"sleep 115; uptime", true},
		{"sleep 175; uptime", true},
		{"date; true; :; wait", true},
		{"ls | tee /tmp/x", true},
		{"S=/tmp/s; cat > $S/x.py <<'EOF'\nx\nEOF\npython3 ${S}/x.py", true},
		{"export S=/tmp/s && $S/bin --help", true},
		{"cd /private/tmp/s && python3 x.py > out.txt", true},
		// Unparseable (a value cut at the storage cap) is kept.
		{`python3 -c "print(1)`, false},
	} {
		if got := noiseCommand(tc.cmd, "/p"); got != tc.noise {
			t.Errorf("noiseCommand(%q) = %v, want %v", tc.cmd, got, tc.noise)
		}
	}
}

// A project that itself lives in a temp directory is not temp work.
func TestNoiseCommandProjectUnderTmp(t *testing.T) {
	for _, tc := range []struct {
		cmd   string
		noise bool
	}{
		{"cd /private/tmp/proj && go test ./...", false},
		{"go test /private/tmp/proj/a_test.go", false},
		{"git -C /private/tmp/proj status", false},
		{"tool --out=/private/tmp/proj/x", false},
		{"go run /private/tmp/proj/scratchpad/x.go", true},
		{"go run /private/tmp/proj2/x.go", true},
	} {
		if got := noiseCommand(tc.cmd, "/private/tmp/proj"); got != tc.noise {
			t.Errorf("noiseCommand(%q) = %v, want %v", tc.cmd, got, tc.noise)
		}
	}
}
