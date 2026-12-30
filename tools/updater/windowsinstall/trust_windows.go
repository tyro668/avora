package windowsinstall

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Pin the leaf that Windows actually verified, not a display name or any
// certificate found in the embedded PKCS#7 bag. The pin is a release policy
// input, never taken from the payload, registry, or install directory.
func verifyPublisher(pkg *os.File, pin string) error {
	name, err := windows.UTF16PtrFromString(pkg.Name())
	if err != nil || len(pin) != 64 {
		return errPackage
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: name, File: windows.Handle(pkg.Fd())}
	state := windows.WinTrustData{
		Size: uint32(unsafe.Sizeof(windows.WinTrustData{})), UIChoice: windows.WTD_UI_NONE,
		RevocationChecks: windows.WTD_REVOKE_WHOLECHAIN, UnionChoice: windows.WTD_CHOICE_FILE,
		StateAction: windows.WTD_STATEACTION_VERIFY, FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
		ProvFlags: windows.WTD_REVOCATION_CHECK_CHAIN_EXCLUDE_ROOT | windows.WTD_DISABLE_MD2_MD4,
	}
	verify := func() error {
		return windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &state)
	}
	err = verify()
	defer func() { state.StateAction = windows.WTD_STATEACTION_CLOSE; _ = verify() }()
	if err != nil || state.StateData == 0 {
		return errPackage
	}
	dll := windows.NewLazySystemDLL("wintrust.dll")
	fromState := dll.NewProc("WTHelperProvDataFromStateData")
	getSigner := dll.NewProc("WTHelperGetProvSignerFromChain")
	getCert := dll.NewProc("WTHelperGetProvCertFromChain")
	if fromState.Find() != nil || getSigner.Find() != nil || getCert.Find() != nil {
		return errPackage
	}
	provider, _, _ := fromState.Call(uintptr(state.StateData))
	if provider == 0 {
		return errPackage
	}
	signer, _, _ := getSigner.Call(provider, 0, 0, 0)
	if signer == 0 {
		return errPackage
	}
	cert, _, _ := getCert.Call(signer, 0)
	// Read bounded prefixes of CRYPT_PROVIDER_CERT and CERT_CONTEXT from
	// this process's trust provider state before WTD_STATEACTION_CLOSE.
	var leaf struct {
		Size    uint32
		Context uintptr
	}
	var ctx struct {
		Encoding uint32
		Data     uintptr
		Size     uint32
	}
	if cert == 0 || !copyTrustData(cert, unsafe.Pointer(&leaf), unsafe.Sizeof(leaf)) || uintptr(leaf.Size) < unsafe.Sizeof(leaf) ||
		!copyTrustData(leaf.Context, unsafe.Pointer(&ctx), unsafe.Sizeof(ctx)) || ctx.Size == 0 || ctx.Size > 1<<20 {
		return errPackage
	}
	der := make([]byte, ctx.Size)
	if !copyTrustData(ctx.Data, unsafe.Pointer(&der[0]), uintptr(ctx.Size)) {
		return errPackage
	}
	sum := sha256.Sum256(der)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), pin) {
		return errPackage
	}
	return nil
}

func copyTrustData(addr uintptr, out unsafe.Pointer, size uintptr) bool {
	var n uintptr
	return addr != 0 && windows.ReadProcessMemory(windows.CurrentProcess(), addr, (*byte)(out), size, &n) == nil && n == size
}
