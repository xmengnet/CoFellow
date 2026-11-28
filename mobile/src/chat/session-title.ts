// 首条输入的本地标题派生（与 Go agentservice.DeriveTitle 同口径）。
//
// 草稿首次发送时才创建会话；创建时带上这句派生标题，列表立刻可读。
// 之后服务端会异步用会话模型生成正式标题（CAS 写回），再替换掉它。

export function deriveTitle(prompt: string, now: Date = new Date()): string {
  let clean = prompt.replace(/\r/g, ' ').replace(/\n/g, ' ').trim();

  // 去掉行首 Markdown 标题/引用/列表符号，避免标题以 "###" 开头。
  for (;;) {
    const trimmed = clean.replace(/^[#>*-—\s0-9.]+/, '');
    if (trimmed === clean) break;
    clean = trimmed.trim();
  }

  clean = clean.split(/\s+/).filter(Boolean).join(' ');
  if (!clean) {
    return `新任务 ${formatStamp(now)}`;
  }

  const runes = Array.from(clean);
  if (runes.length > 40) {
    return `${runes.slice(0, 38).join('')}…`;
  }
  return clean;
}

function formatStamp(now: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(now.getMonth() + 1)}-${pad(now.getDate())} ${pad(now.getHours())}:${pad(
    now.getMinutes(),
  )}`;
}
