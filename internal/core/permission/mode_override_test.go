package permission

import "testing"

// TestService_ModeOverrideOnlyTightens 验证子代理的 permissionMode 只能收紧：
// 父级 yolo + guarded 覆盖要按 guarded 判定；父级 guarded + yolo 覆盖仍按 guarded。
func TestService_ModeOverrideOnlyTightens(t *testing.T) {
	writeReq := func(override Mode) Request {
		req := testRequest("write", false, map[string]string{"file_path": "a.go"})
		req.ModeOverride = &override
		return req
	}

	yoloSvc := NewService(Options{Mode: ModeYolo}, nil)
	mustKind(t, yoloSvc, writeReq(ModeGuarded), Ask)

	guardedSvc := NewService(Options{Mode: ModeGuarded}, nil)
	mustKind(t, guardedSvc, writeReq(ModeYolo), Ask)

	// 同档位或无覆盖时行为不变。
	mustKind(t, yoloSvc, writeReq(ModeYolo), Allow)
}
