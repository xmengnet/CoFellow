package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tempStatePath 让本测试文件里的每个用例都拿到独立的 remote.json，
// 并保证退出时恢复包级覆盖（避免测试之间互相污染）。
func tempStatePath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, RemoteFileName)
	restore := SetStatePath(path)
	t.Cleanup(restore)
	return path
}

func TestGeneratePairingCode_Shape(t *testing.T) {
	code, err := GeneratePairingCode()
	if err != nil {
		t.Fatalf("GeneratePairingCode: %v", err)
	}
	if len(code) != PairingCodeEncodedLen() {
		t.Fatalf("length = %d, want %d (base64url of %d bytes)",
			len(code), PairingCodeEncodedLen(), PairingCodeBytes)
	}
	if !ValidPairingCode(code) {
		t.Fatalf("ValidPairingCode(%q) = false, want true", code)
	}
}

func TestGeneratePairingCode_Unique(t *testing.T) {
	const n = 200
	seen := make(map[string]struct{}, n)
	for i := 0; i < n; i++ {
		code, err := GeneratePairingCode()
		if err != nil {
			t.Fatalf("GeneratePairingCode: %v", err)
		}
		if _, dup := seen[code]; dup {
			t.Fatalf("duplicate pairing code after %d generations: %q", i, code)
		}
		seen[code] = struct{}{}
	}
}

func TestValidPairingCode_Rejects(t *testing.T) {
	valid, err := GeneratePairingCode()
	if err != nil {
		t.Fatalf("GeneratePairingCode: %v", err)
	}

	cases := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"too short", valid[:len(valid)-1]},
		{"too long", valid + "A"},
		{"illegal char", strings.Repeat("!", len(valid))},
		{"space", valid[:10] + " " + valid[11:]},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if ValidPairingCode(tc.in) {
				t.Fatalf("ValidPairingCode(%q) = true, want false", tc.in)
			}
		})
	}
}

func TestLoad_MissingFileIsZeroState(t *testing.T) {
	tempStatePath(t)
	st, err := Load()
	if err != nil {
		t.Fatalf("Load on missing file must not error: %v", err)
	}
	if st.Enabled || st.PairingCode != "" || len(st.Devices) != 0 {
		t.Fatalf("zero state expected, got %+v", st)
	}
}

func TestLoad_CorruptFileIsError(t *testing.T) {
	path := tempStatePath(t)
	if err := os.WriteFile(path, []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("Load on corrupt file must error (not silently drop devices)")
	}
}

func TestEnsurePairingCode(t *testing.T) {
	st, created, err := EnsurePairingCode(State{})
	if err != nil {
		t.Fatalf("EnsurePairingCode: %v", err)
	}
	if !created || !ValidPairingCode(st.PairingCode) {
		t.Fatalf("created=%v code=%q", created, st.PairingCode)
	}
	// 已有时不再新建。
	again, created2, err := EnsurePairingCode(st)
	if err != nil {
		t.Fatal(err)
	}
	if created2 || again.PairingCode != st.PairingCode {
		t.Fatal("EnsurePairingCode must be idempotent")
	}
}

func TestSave_JSONShape(t *testing.T) {
	path := tempStatePath(t)
	code, _ := GeneratePairingCode()
	st := State{Enabled: true, PairingCode: code}
	st, _, _ = RegisterDevice(st, DeviceInfo{DeviceID: "inst_a", Name: "Pixel 9", Kind: KindMobile}, time.Now())
	if err := Save(st); err != nil {
		t.Fatalf("Save: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var probe map[string]any
	if err := json.Unmarshal(raw, &probe); err != nil {
		t.Fatalf("saved json invalid: %v", err)
	}
	if probe["pairingCode"] != code {
		t.Errorf("pairingCode = %v, want %q", probe["pairingCode"], code)
	}
	devs, ok := probe["devices"].([]any)
	if !ok || len(devs) != 1 {
		t.Fatalf("devices shape = %v", probe["devices"])
	}
	if _, has := devs[0].(map[string]any)["capability"]; has {
		t.Error("new format must not write capability field")
	}
}

func TestRemoveDevice(t *testing.T) {
	st := State{}
	st, _, _ = RegisterDevice(st, DeviceInfo{DeviceID: "a"}, time.Now())
	st, _, _ = RegisterDevice(st, DeviceInfo{DeviceID: "b"}, time.Now())
	st, err := RemoveDevice(st, "a")
	if err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}
	if len(st.Devices) != 1 || st.Devices[0].DeviceID != "b" {
		t.Fatalf("after remove devices = %+v", st.Devices)
	}
	if _, err := RemoveDevice(st, "a"); err == nil {
		t.Fatal("RemoveDevice on already-removed device returned nil error")
	}
}

func TestFindDevice_ReturnsCopy(t *testing.T) {
	st := State{}
	st, dev, _ := RegisterDevice(st, DeviceInfo{DeviceID: "inst_a"}, time.Now())
	got, ok := FindDevice(st, dev.DeviceID)
	if !ok {
		t.Fatal("FindDevice missed the device")
	}
	got.Name = "mutated"
	if st.Devices[0].Name == "mutated" {
		t.Fatal("FindDevice returned a shared value, not a copy")
	}
}

func TestTouchDevice(t *testing.T) {
	st := State{}
	st, dev, _ := RegisterDevice(st, DeviceInfo{DeviceID: "inst_a"}, time.Now())
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	st, err := TouchDevice(st, dev.DeviceID, at)
	if err != nil {
		t.Fatalf("TouchDevice: %v", err)
	}
	if !st.Devices[0].LastSeenAt.Equal(at) {
		t.Errorf("LastSeenAt = %v, want %v", st.Devices[0].LastSeenAt, at)
	}
	if _, err := TouchDevice(st, "missing", at); err == nil {
		t.Fatal("TouchDevice on unknown device returned nil error")
	}
}

func TestState_NormalizeSortsByCreatedAt(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	st := State{Devices: []Device{
		{DeviceID: "second", CreatedAt: base.Add(time.Hour)},
		{DeviceID: "first", CreatedAt: base},
	}}
	st.normalize()
	if st.Devices[0].DeviceID != "first" {
		t.Errorf("normalize did not sort by CreatedAt: %s first", st.Devices[0].DeviceID)
	}
}
