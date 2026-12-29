//go:build !windows

package update

// verifyOurs checks the update key's signature of the downloaded file, whose
// checksum was already checked against sha.
func verifyOurs(_, tag, sha string) error {
	sig, err := expectedSig(tag)
	if err != nil {
		return err
	}
	return checkUpdateSig(updateKey, tag, assetName(), sha, sig)
}
