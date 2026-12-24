package auth_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/efzynx/banksal/internal/auth"
)

func TestMultiAccountLifecycleAndRotation(t *testing.T) {
	clk := newClock()
	m := auth.NewManager(false)
	m.SetClock(clk.Now)
	m.SetTTL(2 * time.Hour)

	rec1 := httptest.NewRecorder()
	s1 := m.NewSessionFor(rec1, nil, auth.Identity{UserID: 1, Username: "alice", Role: auth.RoleMember})
	if len(s1.Accounts) != 1 {
		t.Fatalf("expected 1 account, got %d", len(s1.Accounts))
	}

	// Tambah akun kedua merotasi token dan CSRF.
	rec2 := httptest.NewRecorder()
	s2, err := m.AddOrSwitchAccount(rec2, nil, s1.Token, auth.Identity{UserID: 2, Username: "bob", Role: auth.RoleOwner})
	if err != nil {
		t.Fatalf("AddOrSwitchAccount bob: %v", err)
	}
	if s2.Token == s1.Token || s2.CSRF == s1.CSRF {
		t.Fatal("token dan CSRF harus dirotasi saat menambah akun")
	}
	if s2.Identity.UserID != 2 || len(s2.Accounts) != 2 {
		t.Fatalf("unexpected s2: %+v", s2)
	}
	// Token lama sudah tidak berlaku.
	if _, ok := m.Get(newSessionRequest(t, findCookie(t, rec1))); ok {
		t.Fatal("token lama seharusnya tidak valid setelah rotasi")
	}

	// Switch balik ke alice.
	rec3 := httptest.NewRecorder()
	s3, err := m.SwitchAccount(rec3, nil, s2.Token, 1)
	if err != nil {
		t.Fatalf("SwitchAccount alice: %v", err)
	}
	if s3.Identity.UserID != 1 || s3.Token == s2.Token || s3.CSRF == s2.CSRF {
		t.Fatalf("unexpected switch s3: %+v", s3)
	}

	// Batas MaxSessionAccounts.
	cur := s3
	for uid := int64(3); uid <= int64(auth.MaxSessionAccounts); uid++ {
		rec := httptest.NewRecorder()
		cur, err = m.AddOrSwitchAccount(rec, nil, cur.Token, auth.Identity{UserID: uid, Username: "u", Role: auth.RoleMember})
		if err != nil {
			t.Fatalf("add uid %d: %v", uid, err)
		}
	}
	if _, err := m.AddOrSwitchAccount(httptest.NewRecorder(), nil, cur.Token, auth.Identity{UserID: 99, Username: "extra", Role: auth.RoleMember}); !errors.Is(err, auth.ErrSessionAccountLimit) {
		t.Fatalf("expected ErrSessionAccountLimit, got %v", err)
	}

	// DestroyUser pada slot pasif hanya membuang slot tersebut, tidak mematikan akun aktif.
	activeID := cur.Identity.UserID
	if n := m.DestroyUser(1); n != 1 {
		t.Fatalf("DestroyUser(1) = %d, mau 1", n)
	}
	recChk := httptest.NewRecorder()
	reqChk := newSessionRequest(t, httpCookieWrap{Token: cur.Token}.Cookie())
	after, ok := m.Get(reqChk)
	if !ok || after.Identity.UserID != activeID || len(after.Accounts) != auth.MaxSessionAccounts-1 {
		t.Fatalf("sesi aktif seharusnya tetap hidup tanpa uid 1: ok=%v after=%+v", ok, after)
	}

	// Remove akun aktif mengalihkan ke akun tersisa dan merotasi token.
	recRm := httptest.NewRecorder()
	sRm, more, err := m.RemoveAccount(recRm, nil, after.Token, activeID)
	if err != nil || !more || sRm.Identity.UserID == activeID {
		t.Fatalf("RemoveAccount aktif gagal: s=%+v more=%v err=%v", sRm, more, err)
	}
	// DestroyUser pada akun aktif menghapus seluruh sesi.
	if n := m.DestroyUser(sRm.Identity.UserID); n != 1 {
		t.Fatalf("DestroyUser(active) = %d, mau 1", n)
	}
	if _, ok := m.Get(newSessionRequest(t, findCookie(t, recRm))); ok {
		t.Fatal("sesi harus terhapus ketika akun aktif di-DestroyUser")
	}
	_ = recChk
}

type httpCookieWrap struct{ Token string }

func (w httpCookieWrap) Cookie() *http.Cookie {
	return &http.Cookie{Name: auth.CookieName, Value: w.Token}
}
