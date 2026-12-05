package plugin

import (
	"net/url"
	"strings"

	"liyp.cc/cofellow/internal/logging"
)

// pluginLog 记录插件安装、市场拉取与投影诊断。
// 设置页只展示最后一次操作的结果；日志用于事后还原「为什么没装上/没生效」。
var pluginLog = logging.New("adapters.plugin")

// logSafeURL 去掉 query/fragment 再进日志。
// 市场 URL 可能带私有 token（?token=…），日志不应该成为凭据的副本。
func logSafeURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	if u.Host == "" {
		return u.Path
	}
	return u.Host + u.Path
}
