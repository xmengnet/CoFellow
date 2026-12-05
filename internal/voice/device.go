package voice

import (
	koloaudio "github.com/ciranda-dev/kolo-audio"
)

// InputDevice 是一个可录音的输入设备。
//
// ID 由 kolo-audio 给出（Linux 上是对 Pulse 设备名的编码），
// 只保证「同一台机器、系统不改名时稳定」，适合存进配置；
// 跨机器同步配置时不能指望它仍然有效——那正是「跟随系统默认」
// 为空字符串的用处。
type InputDevice struct {
	ID      string
	Name    string
	Default bool
}

// Devices 枚举系统的输入设备。
//
// 返回顺序沿用系统给出的顺序（Linux 上默认设备在前），
// 上层不需要再排序：把「跟随系统默认」放在下拉第一项，
// 其余按原顺序排列即可。
func Devices() ([]InputDevice, error) {
	list, err := koloaudio.Devices(koloaudio.Capture)
	if err != nil {
		return nil, err
	}
	out := make([]InputDevice, 0, len(list))
	for _, d := range list {
		out = append(out, InputDevice{ID: d.ID, Name: d.Name, Default: d.Default})
	}
	return out, nil
}

// DeviceName 返回设备 ID 的展示名；未找到时返回空串。
//
// 配置里存的设备可能已经拔掉或被系统改名，界面据此显示
// 「原设备不可用」而不是把 ID 直接摆给用户看。
func DeviceName(devices []InputDevice, id string) string {
	for _, d := range devices {
		if d.ID == id {
			return d.Name
		}
	}
	return ""
}
