package handlers

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func cookieNamed(rr *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rr.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func tokensOf(sess *Session) (out []string) {
	Sessions.mu.RLock()
	defer Sessions.mu.RUnlock()
	for tok, v := range Sessions.sessions {
		if v == sess {
			out = append(out, tok)
		}
	}
	return out
}

// A changed password ends what a thief may hold: every earlier token - a copy
// of this browser's own included - and every trusted-device cookie. The
// browser that changed it goes on under new ones.
func TestPasswordChangeEndsOldSessionsAndDeviceCookies(t *testing.T) {
	newRotationEnv(t)
	savedKey := deviceKey
	t.Cleanup(func() { deviceKey = savedKey })
	deviceKey = make([]byte, 32)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	stolen := tokensOf(sess)[0]
	second, err := Sessions.Create(m3User, nil)
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := Sessions.Create("other@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Sessions.Delete(stranger) })
	rec := httptest.NewRecorder()
	setDeviceCookie(rec, m3User)
	device := cookieNamed(rec, deviceCookieName)
	if _, ok := trustedDevice(requestWith(device), m3User); !ok {
		t.Fatal("control: the device cookie is not trusted before the change")
	}

	rr := m3ChangePassword(sess, m3Old, m3New, device)
	if rr.Code != http.StatusOK {
		t.Fatalf("change password: %d %s", rr.Code, rr.Body)
	}
	if Sessions.Get(stolen) != nil || Sessions.Get(second) != nil {
		t.Fatal("a token issued before the password change still works")
	}
	if Sessions.Get(stranger) == nil {
		t.Fatal("another account's session was ended")
	}
	c := cookieNamed(rr, sessionCookieName)
	if c == nil || Sessions.Get(c.Value) != sess {
		t.Fatal("the browser that changed the password lost its session")
	}
	if !sess.Wallet.VerifyPassword(m3New) {
		t.Fatal("the kept session's wallet was wiped")
	}
	if _, ok := trustedDevice(requestWith(device), m3User); ok {
		t.Fatal("a trusted-device cookie issued before the password change still counts")
	}
	fresh := cookieNamed(rr, deviceCookieName)
	if fresh == nil {
		t.Fatal("the trusted browser got no new device cookie")
	}
	if _, ok := trustedDevice(requestWith(fresh), m3User); !ok {
		t.Fatal("the new device cookie is not trusted")
	}
}

// A refused change ends nothing, and a browser that was not trusted does not
// become so by changing the password.
func TestPasswordChangeRefusedKeepsSessions(t *testing.T) {
	newRotationEnv(t)
	savedKey := deviceKey
	t.Cleanup(func() { deviceKey = savedKey })
	deviceKey = make([]byte, 32)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	token := tokensOf(sess)[0]
	if rr := m3ChangePassword(sess, "wrong-password", m3New); rr.Code != http.StatusBadRequest {
		t.Fatalf("wrong current password: %d", rr.Code)
	}
	if Sessions.Get(token) != sess {
		t.Fatal("a refused change ended the session")
	}
	rr := m3ChangePassword(sess, m3Old, m3New)
	if rr.Code != http.StatusOK {
		t.Fatalf("change password: %d %s", rr.Code, rr.Body)
	}
	if cookieNamed(rr, deviceCookieName) != nil {
		t.Fatal("an untrusted browser got a device cookie")
	}
}

// A login that finishes an interrupted change gives a device cookie that is
// good for the password now in force.
func TestLoginSettlingAChangeGivesAValidDeviceCookie(t *testing.T) {
	newRotationEnv(t)
	savedKey := deviceKey
	t.Cleanup(func() { deviceKey = savedKey })
	deviceKey = make([]byte, 32)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	m3CrashAt(stageWalletWritten)
	m3ChangePassword(sess, m3Old, m3New)
	rotationStageHook = nil

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/login",
		strings.NewReader(`{"email":"`+m3User+`","password":"`+m3New+`"}`))
	req.RemoteAddr = "203.0.113.9:40000"
	Login(rr, req)
	c := cookieNamed(rr, deviceCookieName)
	if rr.Code != http.StatusOK || c == nil {
		t.Fatalf("login: %d, device cookie %v", rr.Code, c)
	}
	if _, ok := trustedDevice(requestWith(c), m3User); !ok {
		t.Fatal("the cookie of the login that settled the change is not trusted")
	}
}

// The last save of a change fails: the registry still names the old password
// until a login settles it. The old cookies must not count meanwhile, and
// this browser gets none that would (audit 2026-12-28 AUD-03).
func TestUnsettledPasswordChangeTrustsNoDevice(t *testing.T) {
	newRotationEnv(t)
	savedKey := deviceKey
	t.Cleanup(func() { deviceKey = savedKey })
	deviceKey = make([]byte, 32)
	m3Register(t, m3User, m3Old)
	_, sess := m3Login(t, m3User, m3Old)
	rec := httptest.NewRecorder()
	setDeviceCookie(rec, m3User)
	device := cookieNamed(rec, deviceCookieName)

	j, path := Users.j, Users.filePath
	rotationStageHook = func(s string) bool {
		if s == stageWalletWritten {
			Users.j, Users.filePath = nil, filepath.Join(t.TempDir(), "none", "users.json")
		}
		return false
	}
	rr := m3ChangePassword(sess, m3Old, m3New, device)
	rotationStageHook = nil
	Users.j, Users.filePath = j, path
	if rr.Code != http.StatusOK || Users.GetEntry(m3User).PendingPasswordHash == "" {
		t.Fatalf("setup: the change must succeed unsettled: %d %s", rr.Code, rr.Body)
	}
	if _, ok := trustedDevice(requestWith(device), m3User); ok {
		t.Fatal("a cookie from before the change counts while the change is not settled")
	}
	if cookieNamed(rr, deviceCookieName) != nil {
		t.Fatal("the change gave a device cookie that does not count")
	}

	login := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/login",
		strings.NewReader(`{"email":"`+m3User+`","password":"`+m3New+`"}`))
	req.RemoteAddr = "203.0.113.9:40000"
	Login(login, req)
	fresh := cookieNamed(login, deviceCookieName)
	if login.Code != http.StatusOK || fresh == nil {
		t.Fatalf("login with the new password: %d, device cookie %v", login.Code, fresh)
	}
	if _, ok := trustedDevice(requestWith(fresh), m3User); !ok {
		t.Fatal("the cookie of the login that settled the change is not trusted")
	}
	if _, ok := trustedDevice(requestWith(device), m3User); ok {
		t.Fatal("the old cookie counts again after the login")
	}
}
