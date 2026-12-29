package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// Who made an update. The checksum comes from the same place as the file, so it
// only catches a broken download: whoever took over that place could change
// both. So before a downloaded release may run it has to be ours: on Windows by
// its code signature (verify_windows.go), elsewhere by a signature made with the
// update key, whose private half never leaves the maintainer's PC.

// errNotOurs is what the person sees when a download isn't signed by us.
var errNotOurs = errors.New("this update isn't signed by glow, so it wasn't installed")

// updateKey is the public half of the update key.
const updateKey = "Qpgb5TJ6mmhp2oTpmCkLU+BntmyYuTR85Tw8vzkNnww="

// signedText is what the update key signs for one file. The tag and the name are
// in it, so an old release's signature can't be put on a new number.
func signedText(tag, name, sha string) []byte {
	return []byte(fmt.Sprintf("glow-live update\n%s\n%s\n%s\n", tag, name, strings.ToLower(sha)))
}

// checkUpdateSig checks a base64 signature of one release file against key.
func checkUpdateSig(key, tag, name, sha, sig string) error {
	pub, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errNotOurs
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig))
	if err != nil || !ed25519.Verify(ed25519.PublicKey(pub), signedText(tag, name, sha), raw) {
		return errNotOurs
	}
	return nil
}
