package webapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"liyp.cc/cofellow/internal/buddy"
)

// TestBuddiesAvatarPresetsRoute 钉住预设头像接口的路径与内容。
//
// 为什么单独测路径：/api/buddies/ 是 {id} 兜底路由，漏注册整条
// /api/buddies/avatar-presets 时请求会被当成 id 为 "avatar-presets" 的伙伴，
// 返回一个看起来"很像"的 404，手机端只会表现为「头像列表为空」。
func TestBuddiesAvatarPresetsRoute(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/buddies/avatar-presets")
	if err != nil {
		t.Fatalf("GET avatar-presets: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var got struct {
		Presets []buddy.AvatarPreset `json:"presets"`
		Default string               `json:"default"`
		Count   int                  `json:"count"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}

	// 内容必须与 Go 侧唯一的真源一致：手机端只搬数据，不再自己拼一份。
	want := buddy.AvatarPresets()
	if len(got.Presets) != len(want) {
		t.Fatalf("presets = %d, want %d", len(got.Presets), len(want))
	}
	if got.Count != len(want) {
		t.Fatalf("count = %d, want %d", got.Count, len(want))
	}
	if got.Default != buddy.DefaultAvatar {
		t.Fatalf("default = %q, want %q", got.Default, buddy.DefaultAvatar)
	}
	for i, p := range got.Presets {
		if p.Token != want[i].Token {
			t.Fatalf("preset[%d] = %q, want %q", i, p.Token, want[i].Token)
		}
		if p.Kind != want[i].Kind {
			t.Fatalf("preset[%d] %q kind = %q, want %q", i, p.Token, p.Kind, want[i].Kind)
		}
		if p.Shape != want[i].Shape || p.Color != want[i].Color {
			t.Fatalf("preset[%d] %q shape/color = %d/%d, want %d/%d",
				i, p.Token, p.Shape, p.Color, want[i].Shape, want[i].Color)
		}
		if p.Palette != want[i].Palette || p.State != want[i].State {
			t.Fatalf("preset[%d] %q palette/state = %d/%q, want %d/%q",
				i, p.Token, p.Palette, p.State, want[i].Palette, want[i].State)
		}
		// token 必须能被对应的一套解析器认出来（两套互不串门）。
		switch p.Kind {
		case buddy.AvatarPresetKindMascot:
			if _, _, ok := buddy.ParseMascot(p.Token); !ok {
				t.Fatalf("preset[%d] mascot token %q is not parseable", i, p.Token)
			}
		case buddy.AvatarPresetKindAgent:
			if _, _, ok := buddy.ParseAgentAvatar(p.Token); !ok {
				t.Fatalf("preset[%d] agent token %q is not parseable", i, p.Token)
			}
		default:
			t.Fatalf("preset[%d] has unknown kind %q", i, p.Kind)
		}
	}
}

// TestBuddiesAvatarPresetsRejectsNonGet 只读清单不接受写方法。
func TestBuddiesAvatarPresetsRejectsNonGet(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/buddies/avatar-presets", "application/json", nil)
	if err != nil {
		t.Fatalf("POST avatar-presets: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", resp.StatusCode)
	}
}

// TestBuddiesCreateWithAvatarAndModel 覆盖手机端创建所需的完整入参：
// 头像 token 与伙伴专属模型都要落到 Profile / canonical 会话上。
func TestBuddiesCreateWithAvatarAndModel(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	body, _ := json.Marshal(map[string]any{
		"name":           "小满",
		"description":    "长期伙伴",
		"avatar":         "agent:3:2",
		"providerId":     "kiro",
		"modelId":        "minimax-m2.1",
		"reasoningLevel": "medium",
	})
	resp, err := (&http.Client{}).Do(mustRequest(t, http.MethodPost, ts.URL+"/api/buddies", body))
	if err != nil {
		t.Fatalf("POST /api/buddies: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201", resp.StatusCode)
	}

	var profile buddy.Profile
	if err := json.NewDecoder(resp.Body).Decode(&profile); err != nil {
		t.Fatalf("decode profile: %v", err)
	}
	if profile.Avatar != "agent:3:2" {
		t.Fatalf("avatar = %q, want agent:3:2", profile.Avatar)
	}
	if profile.CanonicalSessionID == "" {
		t.Fatal("canonicalSessionId is empty")
	}

	sess, err := server.store.LoadSession(profile.CanonicalSessionID)
	if err != nil {
		t.Fatalf("load canonical session: %v", err)
	}
	if sess.ProviderID != "kiro" || sess.ModelID != "minimax-m2.1" || sess.ReasoningLevel != "medium" {
		t.Fatalf("session model = %q/%q/%q, want kiro/minimax-m2.1/medium",
			sess.ProviderID, sess.ModelID, sess.ReasoningLevel)
	}
}
