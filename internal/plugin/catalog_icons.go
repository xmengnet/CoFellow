package plugin

import "strings"

// 本文件负责在装载期给官方市场目录补齐缺失的图标。
//
// 背景（用户报障「插件市场这些都没图标」）：
// 同一个发布者的插件会同时出现在三条官方通道——云端市场（cofellow-official）、
// ZCode 兼容源（zcode-plugins-official）与随二进制分发的内置快照
// （cofellow-builtin）。三者的快照更新节奏并不同步：
//
//   - 云端目录最早由旧版客户端写入种子，条目里还没有 icon 字段；
//   - 内置快照的 builtin:<name> 随二进制分发，永远有图标；
//   - ZCode 官方目录的 github/gitlab/obsidian 早就有 CDN 图标地址。
//
// 商店按优先级只展示云端那一条，于是「云端条目没图标」直接表现为整屏
// 首字母占位，而真图标就躺在被丢弃的同名条目里。
//
// 修补放在装载期（LoadAllCatalogs）而不是表现层：桌面端、Web 端与手机端
// 都从同一个入口拿目录，修一次就全都有了。

// BackfillOfficialIcons 用同名官方条目的图标补齐缺失项。
//
// 规则：
//   - 只从官方通道（OfficialMarketplacePriority >= 0）借图标，用户自建市场
//     的同名插件属于另一个发布者，不能串用品牌；
//   - 已有图标的条目不覆盖，避免旧快照盖掉新地址；
//   - 条目与 listing 两处同步写入，因为列表读前者、详情页读后者。
func BackfillOfficialIcons(catalogs []MarketplaceCatalog) {
	if len(catalogs) < 2 {
		return
	}

	// 先收集「名字 → 第一个非空图标」，按目录顺序（官方优先级已排前）。
	icons := make(map[string]string)
	for _, cat := range catalogs {
		if cat.Catalog == nil || OfficialMarketplacePriority(cat.ID) < 0 {
			continue
		}
		for _, entry := range cat.Catalog.Plugins {
			if _, ok := icons[entry.Name]; ok {
				continue
			}
			if ref := entryIconRef(entry); ref != "" {
				icons[entry.Name] = ref
			}
		}
	}
	if len(icons) == 0 {
		return
	}

	for i := range catalogs {
		if catalogs[i].Catalog == nil || OfficialMarketplacePriority(catalogs[i].ID) < 0 {
			continue
		}
		entries := catalogs[i].Catalog.Plugins
		for j := range entries {
			if entryIconRef(entries[j]) != "" {
				continue
			}
			ref, ok := icons[entries[j].Name]
			if !ok {
				continue
			}
			setEntryIcon(&entries[j], ref)
		}
	}
}

// entryIconRef 返回条目自带的图标引用（条目字段优先，其次 listing）。
func entryIconRef(entry MarketplaceEntry) string {
	if ref := strings.TrimSpace(entry.Icon); ref != "" {
		return ref
	}
	if entry.Listing != nil {
		return strings.TrimSpace(entry.Listing.Icon)
	}
	return ""
}

// setEntryIcon 把图标写到条目本身与 listing，保证两处读取口径一致。
func setEntryIcon(entry *MarketplaceEntry, ref string) {
	entry.Icon = ref
	if entry.Listing != nil {
		entry.Listing.Icon = ref
	}
}
