package tools

// ToolOutputCapBytes 是单条工具结果进入模型上下文的上限。
//
// 调度器在工具结算后统一按这个预算裁剪（保留头尾），Bash 前台也据此决定
// 「是否额外附上完整输出文件路径」：超过这个量的正文一定会被裁掉，只有把
// 路径写进结果末尾，模型才知道完整内容在哪里。
const ToolOutputCapBytes = 8 * 1024
