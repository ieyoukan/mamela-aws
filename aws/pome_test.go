package aws_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ieyoukan/mamela-aws/aws"
	"github.com/ieyoukan/mamela/provider/protocol"
)

// The program in the Pome is exactly a build of this source (build.sh), and its manifest file
// names it.
func TestPomeProgramIsTheBuild(t *testing.T) {
	out := filepath.Join(t.TempDir(), "provider.wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", out, "../cmd/aws-provider")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOWORK=off")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	built, _ := os.ReadFile(out)
	committed, err := os.ReadFile("../pome/provider.wasm")
	if err != nil || !bytes.Equal(built, committed) {
		t.Fatal("pome/provider.wasm is not a build of this source: run ./build.sh")
	}
	sum := sha256.Sum256(committed)
	toml, _ := os.ReadFile("../pome/mamela-provider.toml")
	if !strings.Contains(string(toml), `sha256 = "`+hex.EncodeToString(sum[:])+`"`) {
		t.Error("pome/mamela-provider.toml does not name the program: run ./build.sh")
	}
	// The typed declarations (src/kinds.emel) are what the manifest generates, with the Mamela of
	// tools.mod (the one the Pome depends on).
	check := exec.Command("go", "tool", "-modfile=../tools.mod", "mamela", "provider", "pome", "--check", "--out", "src/kinds.emel", "../pome")
	check.Env = append(os.Environ(), "GOWORK=off")
	if b, err := check.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, b)
	}
}

// The hand-written effects of the Pome (src/lib.emel), grouped by permission (Network, Compute,
// Containers, Logs, Iam), say for each kind what the manifest says. The group's comment has a bullet
// for the kind (`- \`AwsVpc\` ...`): every operation by name, the IAM actions each supported one
// needs, and the generated effect that lists them with their targets. The comment of the operation
// that declares the kind (it names the kind: "(\`AwsVpc\`)") says the approval a planned operation
// waits for, and whether removing a resource from the declaration deletes or keeps it. An editor
// shows these comments over `aws.vpc(...)`, so they must not drift from the program.
func TestHandWrittenEffectsSayWhatTheManifestSays(t *testing.T) {
	src, err := os.ReadFile("../pome/src/lib.emel")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(src), "\n")
	// Comments wrap anywhere: compare without the line breaks and comment markers.
	flat := func(ls []string) string {
		return strings.Join(strings.Fields(strings.ReplaceAll(strings.Join(ls, "\n"), "##", " ")), " ")
	}
	bulletRe := regexp.MustCompile("^## - `(Aws[A-Za-z0-9]+)`")
	kindRe := regexp.MustCompile("\\(`(Aws[A-Za-z0-9]+)`\\)")
	bullets := map[protocol.ResourceKind]string{} // kind: its bullet in its group's comment
	ops := map[protocol.ResourceKind]string{}     // kind: the comment of the operation that declares it
	for i, l := range lines {
		if !strings.HasPrefix(l, "pub effect ") {
			continue
		}
		start := i
		for start > 0 && strings.HasPrefix(lines[start-1], "##") {
			start--
		}
		var kind protocol.ResourceKind
		var bullet []string
		flush := func() {
			if kind != "" {
				bullets[kind] = flat(bullet)
			}
			kind, bullet = "", nil
		}
		for _, d := range lines[start:i] {
			if m := bulletRe.FindStringSubmatch(d); m != nil {
				flush()
				kind = protocol.ResourceKind(m[1])
			} else if !strings.HasPrefix(d, "##   ") {
				flush()
			}
			if kind != "" {
				bullet = append(bullet, d)
			}
		}
		flush()
		var comment []string
		for _, b := range lines[i+1:] {
			if b == "}" {
				break
			}
			switch line := strings.TrimSpace(b); {
			case strings.HasPrefix(line, "##"):
				comment = append(comment, line)
			case strings.HasPrefix(line, "fn "):
				doc := flat(comment)
				if m := kindRe.FindStringSubmatch(doc); m != nil {
					ops[protocol.ResourceKind(m[1])] = doc
				} else {
					t.Errorf("%s: its comment names no kind (`AwsVpc`)", line)
				}
				comment = nil
			}
		}
	}
	for _, k := range aws.Provider.Manifest().Kinds {
		if len(k.Spec) == 0 {
			continue
		}
		bullet, ok := bullets[k.Kind]
		if !ok {
			t.Errorf("%s: no bullet for it in the comment of a group in pome/src/lib.emel", k.Kind)
		}
		op, ok := ops[k.Kind]
		if !ok {
			t.Errorf("%s: no operation in pome/src/lib.emel declares it (its comment names it)", k.Kind)
		}
		inBullet := []string{"`Kinds." + string(k.Kind) + "s`"}
		var inOp []string
		planned, removes := false, false
		for _, o := range k.Operations {
			inBullet = append(inBullet, "`"+string(o.Op)+"`")
			if o.Support != protocol.Supported {
				continue
			}
			planned = planned || !o.Explicit
			removes = removes || o.Removes
			for _, n := range o.Needs {
				inBullet = append(inBullet, n.Capability)
			}
		}
		if planned {
			inOp = append(inOp, "with an approval unless every request it sends is of an effect the policy's `autoProviderEffects` allows")
		}
		if removes {
			inOp = append(inOp, "Removing it from the declaration deletes it")
		} else {
			inOp = append(inOp, "from the declaration keeps it")
		}
		for _, w := range inBullet {
			if !strings.Contains(bullet, w) {
				t.Errorf("%s: its bullet in the group's comment does not say %q", k.Kind, w)
			}
		}
		for _, w := range inOp {
			if !strings.Contains(op, w) {
				t.Errorf("%s: the comment of its operation does not say %q", k.Kind, w)
			}
		}
	}
}
