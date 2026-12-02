package egressproxy

import (
	"fmt"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
)

// The approval dialog is a CFUserNotification, which CoreFoundation shows for
// processes without an application bundle, such as a launchd agent. It is
// loaded with purego so the binary still builds without cgo.

const (
	cfStringEncodingUTF8 = 0x08000100
	// The caution icon.
	cfUserNotificationCautionAlertLevel = 1
	// The low bits of the response say which button was pressed.
	cfUserNotificationDefaultResponse   = 0
	cfUserNotificationAlternateResponse = 1
	cfUserNotificationOtherResponse     = 2
)

type promptAPI struct {
	stringCreate func(alloc uintptr, bytes *byte, n int, encoding uint32, external bool) uintptr
	release      func(ref uintptr)
	displayAlert func(timeout float64, flags uintptr, icon, sound, localization, header, message, defaultButton, alternateButton, otherButton uintptr, response *uintptr) int32
}

var loadPrompt = sync.OnceValues(func() (*promptAPI, error) {
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("load CoreFoundation: %w", err)
	}
	api := &promptAPI{}
	purego.RegisterLibFunc(&api.stringCreate, cf, "CFStringCreateWithBytes")
	purego.RegisterLibFunc(&api.release, cf, "CFRelease")
	purego.RegisterLibFunc(&api.displayAlert, cf, "CFUserNotificationDisplayAlert")
	return api, nil
})

// promptText is the dialog's title and message.
func promptText(req PromptRequest) (string, string) {
	who := "The container " + req.Container
	if req.Workspace != "" {
		who = "The container of " + req.Workspace
	}
	return "Isodev: release the “" + req.Helper + "” credential?",
		who + " asks for the output of the credential helper “" + req.Helper + "”.\n\n" +
			"Everything in the container will be able to read and copy it. Always Allow applies to this workspace until the egress proxy restarts."
}

func promptUser(req PromptRequest) (Decision, error) {
	api, err := loadPrompt()
	if err != nil {
		return Deny, err
	}
	var refs []uintptr
	str := func(s string) uintptr {
		b := []byte(s)
		ref := api.stringCreate(0, &b[0], len(b), cfStringEncodingUTF8, false)
		runtime.KeepAlive(b)
		refs = append(refs, ref)
		return ref
	}
	defer func() {
		for _, ref := range refs {
			api.release(ref)
		}
	}()
	title, message := promptText(req)
	// Deny is the default button, so pressing Return doesn't release anything.
	var response uintptr
	status := api.displayAlert(req.Timeout.Seconds(), cfUserNotificationCautionAlertLevel, 0, 0, 0,
		str(title), str(message), str("Deny"), str("Allow Once"), str("Always Allow"), &response)
	if status != 0 {
		return Deny, fmt.Errorf("show the approval dialog: status %d; is the proxy running in your login session?", status)
	}
	switch response & 0x3 {
	case cfUserNotificationAlternateResponse:
		return AllowOnce, nil
	case cfUserNotificationOtherResponse:
		return AlwaysAllow, nil
	case cfUserNotificationDefaultResponse:
		return Deny, nil
	}
	return Deny, nil // The dialog timed out.
}
