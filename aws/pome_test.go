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

// The hand-written effects of the Pome (src/lib.emel) say, for their kind, what the manifest says:
// every operation by name, the IAM actions each supported one needs, the approval a planned one
// waits for, and whether removing a resource from the declaration deletes or keeps it; and they
// point to the generated effect that lists the needs with their targets. An editor shows these
// comments over `aws.vpc(...)`, so they must not drift from the program.
func TestHandWrittenEffectsSayWhatTheManifestSays(t *testing.T) {
	src, err := os.ReadFile("../pome/src/lib.emel")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(src), "\n")
	effects := map[protocol.ResourceKind]string{} // kind: the effect's comments and body
	kindRe := regexp.MustCompile("\\(`(Aws[A-Za-z0-9]+)`\\)")
	for i, l := range lines {
		name, ok := strings.CutPrefix(l, "pub effect ")
		if !ok {
			continue
		}
		var text []string
		for j := i - 1; j >= 0 && strings.HasPrefix(lines[j], "##"); j-- {
			text = append([]string{lines[j]}, text...)
		}
		for j := i + 1; j < len(lines) && lines[j] != "}"; j++ {
			text = append(text, lines[j])
		}
		doc := strings.Join(text, "\n")
		m := kindRe.FindStringSubmatch(doc)
		if m == nil {
			t.Errorf("effect %s: its comment names no kind (`AwsVpc`)", strings.TrimSuffix(name, " {"))
			continue
		}
		// Comments wrap anywhere: compare without the line breaks and comment markers.
		effects[protocol.ResourceKind(m[1])] = strings.Join(strings.Fields(strings.ReplaceAll(doc, "##", " ")), " ")
	}
	for _, k := range aws.Provider.Manifest().Kinds {
		if len(k.Spec) == 0 {
			continue
		}
		doc, ok := effects[k.Kind]
		if !ok {
			t.Errorf("%s: no hand-written effect in pome/src/lib.emel", k.Kind)
			continue
		}
		want := []string{"`Kinds." + string(k.Kind) + "s`"}
		planned, removes := false, false
		for _, op := range k.Operations {
			want = append(want, "`"+string(op.Op)+"`")
			if op.Support != protocol.Supported {
				continue
			}
			planned = planned || !op.Explicit
			removes = removes || op.Removes
			for _, n := range op.Needs {
				want = append(want, n.Capability)
			}
		}
		if planned {
			want = append(want, "with an approval unless every request it sends is of an effect the policy's `autoProviderEffects` allows")
		}
		if removes {
			want = append(want, "Removing it from the declaration deletes it")
		} else {
			want = append(want, "from the declaration keeps it")
		}
		for _, w := range want {
			if !strings.Contains(doc, w) {
				t.Errorf("%s: the hand-written effect does not say %q", k.Kind, w)
			}
		}
	}
}
