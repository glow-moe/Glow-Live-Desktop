package update

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// publisher is the company in our code-signing certificate. The certificate
// itself is a new one every few days (Azure Trusted Signing), the name isn't.
const publisher = "SplitFlux LLC"

var (
	wintrust          = windows.NewLazySystemDLL("wintrust.dll")
	procVerifyTrust   = wintrust.NewProc("WinVerifyTrustEx")
	procProvData      = wintrust.NewProc("WTHelperProvDataFromStateData")
	procSigner        = wintrust.NewProc("WTHelperGetProvSignerFromChain")
	procSignerCert    = wintrust.NewProc("WTHelperGetProvCertFromChain")
	procCertNameStr   = windows.NewLazySystemDLL("crypt32.dll").NewProc("CertGetNameStringW")
	genericVerifyV2   = windows.GUID{Data1: 0xaac56b, Data2: 0xcd44, Data3: 0x11d0, Data4: [8]byte{0x8c, 0xc2, 0x00, 0xc0, 0x4f, 0xc2, 0x95, 0xee}}
	organizationOID   = []byte("2.5.4.10\x00")
	invalidWindowHwnd = ^uintptr(0)
)

const (
	wtdUINone          = 2
	wtdRevokeNone      = 0
	wtdRevokeChain     = 1
	wtdChoiceFile      = 1
	wtdActionVerify    = 1
	wtdActionClose     = 2
	certNameAttr       = 3
	certERevocation    = 0x800B010E // CERT_E_REVOCATION_FAILURE
	cryptERevokeAway   = 0x80092013 // CRYPT_E_REVOCATION_OFFLINE
	cryptENoRevocation = 0x80092012 // CRYPT_E_NO_REVOCATION_CHECK
)

type trustFile struct {
	size    uint32
	path    *uint16
	file    windows.Handle
	subject *windows.GUID
}

type trustData struct {
	size        uint32
	policy      uintptr
	sip         uintptr
	ui          uint32
	revocation  uint32
	unionChoice uint32
	file        *trustFile
	action      uint32
	state       windows.Handle
	url         *uint16
	provFlags   uint32
	uiContext   uint32
	sigSettings uintptr
}

// providerCert is the start of CRYPT_PROVIDER_CERT.
type providerCert struct {
	size uint32
	cert uintptr
}

// verifyOurs checks that Windows trusts the file's signature and that it is
// ours. The tag and checksum aren't needed: the signature covers the file.
func verifyOurs(path, _, _ string) error {
	org, err := signerOrg(path)
	if err != nil || org != publisher {
		return errNotOurs
	}
	return nil
}

// signerOrg is the company in a file's trusted signature, an error when it has
// none or was changed after signing. A certificate Windows can look up as
// revoked is refused; being offline for that look-up isn't a refusal.
func signerOrg(path string) (string, error) {
	org, code := trustedOrg(path, wtdRevokeChain)
	if code == certERevocation || code == cryptERevokeAway || code == cryptENoRevocation {
		org, code = trustedOrg(path, wtdRevokeNone)
	}
	if code != 0 {
		return "", syscall.Errno(code)
	}
	return org, nil
}

func trustedOrg(path string, revocation uint32) (org string, code uint32) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", uint32(windows.ERROR_INVALID_NAME)
	}
	file := &trustFile{path: p}
	file.size = uint32(unsafe.Sizeof(*file))
	data := &trustData{ui: wtdUINone, revocation: revocation, unionChoice: wtdChoiceFile, file: file, action: wtdActionVerify}
	data.size = uint32(unsafe.Sizeof(*data))
	call := func() uint32 {
		r, _, _ := procVerifyTrust.Call(invalidWindowHwnd, uintptr(unsafe.Pointer(&genericVerifyV2)), uintptr(unsafe.Pointer(data)))
		return uint32(r)
	}
	code = call()
	if code == 0 {
		org = orgOf(data.state)
	}
	data.action = wtdActionClose
	call()
	return org, code
}

// orgOf reads the company from the certificate the check above went by, not
// from a second look at the file.
func orgOf(state windows.Handle) string {
	prov, _, _ := procProvData.Call(uintptr(state))
	if prov == 0 {
		return ""
	}
	signer, _, _ := procSigner.Call(prov, 0, 0, 0)
	if signer == 0 {
		return ""
	}
	pc, _, _ := procSignerCert.Call(signer, 0)
	if pc == 0 {
		return ""
	}
	cert := (*providerCert)(*(*unsafe.Pointer)(unsafe.Pointer(&pc))).cert
	if cert == 0 {
		return ""
	}
	buf := make([]uint16, 256)
	procCertNameStr.Call(cert, certNameAttr, 0, uintptr(unsafe.Pointer(&organizationOID[0])), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf)
}
