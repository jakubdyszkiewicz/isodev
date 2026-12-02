package secrets

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// The Keychain is used through Security.framework, loaded with purego so the
// binary still builds without cgo. Isodev doesn't run /usr/bin/security: items
// created through that tool are readable by every process that runs it, while
// an item created here is readable only by this binary. Any other program
// that asks for it makes macOS prompt the user.

const (
	keychainService = "isodev-egress-proxy"

	errSecItemNotFound         = -25300
	errSecUserCanceled         = -128
	errSecAuthFailed           = -25293
	errSecInteractionNotAllow  = -25308
	kCFStringEncodingUTF8      = 0x08000100
	coreFoundationFrameworkLib = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
	securityFrameworkLib       = "/System/Library/Frameworks/Security.framework/Security"
)

type keychainAPI struct {
	cfStringCreateWithBytes func(alloc uintptr, bytes *byte, n int, encoding uint32, external bool) uintptr
	cfDataCreate            func(alloc uintptr, bytes *byte, n int) uintptr
	cfDataGetLength         func(data uintptr) int
	cfDataGetBytePtr        func(data uintptr) unsafe.Pointer
	cfDictionaryCreate      func(alloc uintptr, keys, values *uintptr, n int, keyCallbacks, valueCallbacks uintptr) uintptr
	cfRelease               func(ref uintptr)
	secItemAdd              func(attributes uintptr, result *uintptr) int32
	secItemCopyMatching     func(query uintptr, result *uintptr) int32
	secItemDelete           func(query uintptr) int32

	keyCallbacks, valueCallbacks uintptr
	class, classGenericPassword  uintptr
	attrService, attrAccount     uintptr
	attrLabel, valueData         uintptr
	returnData, matchLimit       uintptr
	matchLimitOne, booleanTrue   uintptr
}

var loadKeychain = sync.OnceValues(func() (*keychainAPI, error) {
	cf, err := purego.Dlopen(coreFoundationFrameworkLib, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("load CoreFoundation: %w", err)
	}
	sec, err := purego.Dlopen(securityFrameworkLib, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("load Security framework: %w", err)
	}
	api := &keychainAPI{}
	purego.RegisterLibFunc(&api.cfStringCreateWithBytes, cf, "CFStringCreateWithBytes")
	purego.RegisterLibFunc(&api.cfDataCreate, cf, "CFDataCreate")
	purego.RegisterLibFunc(&api.cfDataGetLength, cf, "CFDataGetLength")
	purego.RegisterLibFunc(&api.cfDataGetBytePtr, cf, "CFDataGetBytePtr")
	purego.RegisterLibFunc(&api.cfDictionaryCreate, cf, "CFDictionaryCreate")
	purego.RegisterLibFunc(&api.cfRelease, cf, "CFRelease")
	purego.RegisterLibFunc(&api.secItemAdd, sec, "SecItemAdd")
	purego.RegisterLibFunc(&api.secItemCopyMatching, sec, "SecItemCopyMatching")
	purego.RegisterLibFunc(&api.secItemDelete, sec, "SecItemDelete")

	// The callback structures are passed by address; the other symbols are
	// variables that hold the constant.
	for _, s := range []struct {
		target *uintptr
		lib    uintptr
		name   string
		deref  bool
	}{
		{&api.keyCallbacks, cf, "kCFTypeDictionaryKeyCallBacks", false},
		{&api.valueCallbacks, cf, "kCFTypeDictionaryValueCallBacks", false},
		{&api.booleanTrue, cf, "kCFBooleanTrue", true},
		{&api.class, sec, "kSecClass", true},
		{&api.classGenericPassword, sec, "kSecClassGenericPassword", true},
		{&api.attrService, sec, "kSecAttrService", true},
		{&api.attrAccount, sec, "kSecAttrAccount", true},
		{&api.attrLabel, sec, "kSecAttrLabel", true},
		{&api.valueData, sec, "kSecValueData", true},
		{&api.returnData, sec, "kSecReturnData", true},
		{&api.matchLimit, sec, "kSecMatchLimit", true},
		{&api.matchLimitOne, sec, "kSecMatchLimitOne", true},
	} {
		addr, err := purego.Dlsym(s.lib, s.name)
		if err != nil {
			return nil, fmt.Errorf("find %s: %w", s.name, err)
		}
		if s.deref {
			// addr is the address of a C variable, outside the Go heap.
			addr = **(**uintptr)(unsafe.Pointer(&addr)) //nolint:gosec // Reads a framework constant.
		}
		*s.target = addr
	}
	return api, nil
})

// Keychain stores secrets as generic passwords in the user's login keychain.
type Keychain struct{}

func platformStore() Store { return Keychain{} }

func (Keychain) Location() string { return "the macOS Keychain" }

func (a *keychainAPI) str(s string) uintptr {
	b := []byte(s)
	if len(b) == 0 {
		return a.cfStringCreateWithBytes(0, nil, 0, kCFStringEncodingUTF8, false)
	}
	ref := a.cfStringCreateWithBytes(0, &b[0], len(b), kCFStringEncodingUTF8, false)
	runtime.KeepAlive(b)
	return ref
}

// dict builds a CFDictionary and returns it with a function that releases it
// and the values created for it.
func (a *keychainAPI) dict(name string, extra map[uintptr]uintptr, owned ...uintptr) (uintptr, func()) {
	service, account := a.str(keychainService), a.str(name)
	keys := []uintptr{a.class, a.attrService, a.attrAccount}
	values := []uintptr{a.classGenericPassword, service, account}
	for k, v := range extra {
		keys, values = append(keys, k), append(values, v)
	}
	d := a.cfDictionaryCreate(0, &keys[0], &values[0], len(keys), a.keyCallbacks, a.valueCallbacks)
	runtime.KeepAlive(keys)
	runtime.KeepAlive(values)
	return d, func() {
		a.cfRelease(d)
		a.cfRelease(service)
		a.cfRelease(account)
		for _, o := range owned {
			a.cfRelease(o)
		}
	}
}

func keychainError(action, name string, status int32) error {
	switch status {
	case errSecItemNotFound:
		return ErrNotFound
	case errSecUserCanceled, errSecAuthFailed:
		return fmt.Errorf("%s %q in the Keychain: access was denied", action, name)
	case errSecInteractionNotAllow:
		return fmt.Errorf("%s %q in the Keychain: the keychain is locked and macOS can't ask to unlock it here; unlock the login keychain first", action, name)
	}
	return fmt.Errorf("%s %q in the Keychain: OSStatus %d", action, name, status)
}

func (Keychain) Get(name string) ([]byte, error) {
	if err := checkName(name); err != nil {
		return nil, err
	}
	a, err := loadKeychain()
	if err != nil {
		return nil, err
	}
	query, release := a.dict(name, map[uintptr]uintptr{a.returnData: a.booleanTrue, a.matchLimit: a.matchLimitOne})
	defer release()
	var result uintptr
	if status := a.secItemCopyMatching(query, &result); status != 0 {
		return nil, keychainError("read", name, status)
	}
	defer a.cfRelease(result)
	n := a.cfDataGetLength(result)
	out := make([]byte, n)
	if n > 0 {
		copy(out, unsafe.Slice((*byte)(a.cfDataGetBytePtr(result)), n)) //nolint:gosec // Copies the CFData before it is released.
	}
	return out, nil
}

// Set replaces the item instead of updating it, so that the new item's access
// list names the binary that wrote it. After an upgrade, storing a secret
// again therefore also ends the access prompts for it.
func (k Keychain) Set(name string, value []byte) error {
	if err := checkName(name); err != nil {
		return err
	}
	if len(value) == 0 {
		return fmt.Errorf("secret %q is empty", name)
	}
	a, err := loadKeychain()
	if err != nil {
		return err
	}
	if err := k.Delete(name); err != nil && err != ErrNotFound {
		return err
	}
	data := a.cfDataCreate(0, &value[0], len(value))
	runtime.KeepAlive(value)
	label := a.str("Isodev egress proxy: " + name)
	attributes, release := a.dict(name, map[uintptr]uintptr{a.valueData: data, a.attrLabel: label}, data, label)
	defer release()
	if status := a.secItemAdd(attributes, nil); status != 0 {
		return keychainError("store", name, status)
	}
	return nil
}

func (Keychain) Delete(name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	a, err := loadKeychain()
	if err != nil {
		return err
	}
	query, release := a.dict(name, nil)
	defer release()
	if status := a.secItemDelete(query); status != 0 {
		return keychainError("delete", name, status)
	}
	return nil
}
