package oqs

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/qwid-org/qwid-node/logger"
)

// PinnedRelease is the liboqs release the network runs (stage 3E section 6,
// CRYPTOIMPL-04; CI's pin, .github/workflows/ci.yml). Two nodes on liboqs
// builds that verify a signature differently would disagree on a block; the
// version gate refuses an older library, and the known answers
// (EnsureSchemesInForce) check the algorithms themselves.
const PinnedRelease = "0.13.0"

var versionPattern = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(-.+)?$`)

// CheckLiboqsVersion judges a liboqs version string MAJOR.MINOR.PATCH[-suffix]
// against PinnedRelease: below the pin, or unreadable, is an error; the pin
// with a suffix (a pre-release tree cannot be told from the release by its
// string) or a newer release is a warning naming both, and the known answers
// decide; exactly the pin is neither.
func CheckLiboqsVersion(v string) (warning string, err error) {
	got, suffix, ok := parseVersion(v)
	if !ok {
		return "", fmt.Errorf("cannot read the liboqs version %q - install liboqs %s", v, PinnedRelease)
	}
	pin, _, _ := parseVersion(PinnedRelease)
	for i := range got {
		if got[i] < pin[i] {
			return "", fmt.Errorf("liboqs %s is older than the pinned %s", v, PinnedRelease)
		}
		if got[i] > pin[i] {
			break
		}
	}
	if got == pin && suffix == "" {
		return "", nil
	}
	return fmt.Sprintf("WARNING: liboqs %s is not the pinned release %s - the known answers of the signature schemes decide", v, PinnedRelease), nil
}

func parseVersion(v string) (n [3]int, suffix string, ok bool) {
	m := versionPattern.FindStringSubmatch(v)
	if m == nil {
		return n, "", false
	}
	for i := 0; i < 3; i++ {
		x, err := strconv.Atoi(m[i+1])
		if err != nil {
			return n, "", false
		}
		n[i] = x
	}
	return n, m[4], true
}

// DefaultSchemes are the compiled default schemes (NewConfigEnc1/2): what a
// process checks while it knows no chain's schemes.
func DefaultSchemes() []string {
	return []string{NewConfigEnc1().SigName, NewConfigEnc2().SigName}
}

// CheckLibraryVersion is the version gate every process that verifies chain
// signatures runs at start, unconditionally: the linked liboqs against the
// pin. It writes the version line and any warning to out.
func CheckLibraryVersion(out io.Writer) error {
	v := OQSVersion()
	warning, err := CheckLiboqsVersion(v)
	if err != nil {
		return err
	}
	line := fmt.Sprintf("liboqs %s (pinned %s)", v, PinnedRelease)
	if warning != "" {
		line = warning
	}
	fmt.Fprintln(out, line)
	logger.GetLogger().Println(line)
	return nil
}

// CheckSchemes checks the known answers of the schemes this process runs
// (EnsureSchemesInForce) and writes one line with the time it took to out.
func CheckSchemes(out io.Writer, schemes ...string) error {
	return checkSchemesWith(out, EnsureSchemesInForce, schemes)
}

// CheckProvisionalSchemes is CheckSchemes for schemes a wallet front end runs
// only until its node names the schemes in force (EnsureProvisionalSchemes):
// a failure refuses signing until then and never stops the process.
func CheckProvisionalSchemes(out io.Writer, schemes ...string) error {
	return checkSchemesWith(out, EnsureProvisionalSchemes, schemes)
}

func checkSchemesWith(out io.Writer, ensure func(...string) error, schemes []string) error {
	start := time.Now()
	if err := ensure(schemes...); err != nil {
		return err
	}
	line := fmt.Sprintf("liboqs known answers of %v checked in %v", schemes, time.Since(start).Round(time.Microsecond))
	for _, s := range schemes {
		if !HasKnownAnswer(s) {
			line += fmt.Sprintf("\nWARNING: no known answer for signature scheme %s - its liboqs implementation is not checked", s)
		}
	}
	fmt.Fprintln(out, line)
	logger.GetLogger().Println(line)
	return nil
}

// exitProcess stops the process; a variable only so a test can watch it.
var exitProcess = os.Exit

// RequireLibraryVersion runs CheckLibraryVersion on standard error and stops
// the process with one FATAL line below the pin.
func RequireLibraryVersion() {
	if err := CheckLibraryVersion(os.Stderr); err != nil {
		StopForLibrary(err)
	}
}

// RequireKnownAnswers checks schemes (CheckSchemes on standard error) and
// stops the process with one FATAL line on a failure: for the node and the
// CLI tools that stop on a known-answer failure - cmd/mining, genesisTool,
// recoverKey and saleBot (StopProcessOnKnownAnswerFailure) - never for a
// wallet front end (webui, website, Qt, sendingTransaction), which keeps
// running on the refusal (KnownAnswerRefusal).
func RequireKnownAnswers(schemes ...string) {
	if err := CheckSchemes(os.Stderr, schemes...); err != nil {
		StopForLibrary(err)
	}
}

// StopForLibrary stops the process on a failed version gate or known answer,
// with one FATAL line saying what the operator must do (node-local: never a
// verdict on a block or a peer).
func StopForLibrary(err error) {
	msg := fmt.Sprintf("FATAL: %v", err)
	if !strings.Contains(msg, "install liboqs") {
		msg += " - install liboqs " + PinnedRelease
	}
	msg += "; the process stops"
	fmt.Fprintln(os.Stderr, msg)
	logger.GetLogger().Println(msg)
	exitProcess(1)
}
