const path = require('path');
const { getDefaultConfig } = require('expo/metro-config');

/**
 * Metro 配置。
 *
 * shared/ 在 mobile/ 之外（仓库根），Metro 默认只监听项目根：
 *   - watchFolders 让它也在 watch 范围内（改 shared 会热更新）；
 *   - extraNodeModules 让 `@shared/xxx` 解析到那一层目录。
 *
 * 刻意不用 npm workspace：那会把 node_modules 提升到仓库根，破坏 Expo/Metro
 * 的扁平依赖假设，也会打断 worktree 软链主仓库 node_modules 的既有工作流。
 *
 * @type {import('expo/metro-config').MetroConfig}
 */
const config = getDefaultConfig(__dirname);

const sharedDir = path.resolve(__dirname, '../shared');
config.watchFolders = [sharedDir];
config.resolver.extraNodeModules = {
  ...config.resolver.extraNodeModules,
  '@shared': sharedDir,
};

module.exports = config;
