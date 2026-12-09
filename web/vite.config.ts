import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import path from 'path';

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
      // shared/ 在 web/ 之外，是两端（web + mobile）共用的纯逻辑层。
      '@shared': path.resolve(__dirname, '../shared'),
    },
  },
  server: {
    port: 3000,
    // shared/ 在项目根之外，Vite 默认会 403 拒绝读取项目外的文件。
    fs: {
      allow: [path.resolve(__dirname, '..')],
    },
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:5735',
        changeOrigin: true,
       ws: true,
      },
    },
  },
  build: {
    // 产物落在 internal/webstatic/static：那个包只做 embed + 静态托管，
    // 不依赖业务代码，WebView 宿主与 HTTP API 服务共用同一份。
    outDir: '../internal/webstatic/static',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1600,
    rollupOptions: {
      output: {
        manualChunks(id) {
          // 动态加载的图表与重型算法模块细粒度拆分，避免单一超大 chunk
         if (id.includes('node_modules/@xterm')) {
           return 'vendor-xterm';
         }
          if (id.includes('node_modules/katex')) {
            return 'vendor-katex';
          }
          if (id.includes('node_modules/cytoscape')) {
            return 'vendor-cytoscape';
          }
          if (id.includes('node_modules/d3-')) {
            return 'vendor-d3';
          }
          if (id.includes('node_modules/dagre')) {
            return 'vendor-dagre';
          }
          // 代码高亮库单独拆分，减轻首屏主包负担
          if (id.includes('node_modules/highlight.js') || id.includes('node_modules/rehype-highlight')) {
            return 'vendor-highlight';
          }
          // React 核心库拆分
          if (id.includes('node_modules/react/') || id.includes('node_modules/react-dom/') || id.includes('node_modules/scheduler/')) {
            return 'vendor-react';
          }
          // Markdown 解析器
          if (
            id.includes('node_modules/react-markdown') ||
            id.includes('node_modules/remark-') ||
            id.includes('node_modules/micromark') ||
            id.includes('node_modules/unified')
          ) {
            return 'vendor-markdown';
          }
          // Base UI 与浮层库
          if (id.includes('node_modules/@base-ui') || id.includes('node_modules/@floating-ui')) {
            return 'vendor-ui';
          }
        },
      },
    },
  },
});
