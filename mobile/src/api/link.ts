// 配对链接解析：从用户粘贴的一段文本里判断「连哪台桌面、怎么连」。
//
// 逐条移植自 Go 版 internal/mobile/link/link.go（那里有完整用例）。
// 为什么不能简单 URL.parse 了事：用户是**手打或粘贴**的，现实输入包括
// 全角标点、键盘插入的空格、前后尖括号、多余的 hash 路由、以及
// 误粘成桌面控制端点（wss://host/agent）。这些都必须给出可操作的提示，
// 而不是一句"无效链接"。

export const CAPABILITY_PATH_PREFIX = '/c/';
export const MIN_CAPABILITY_LEN = 20;
export const MAX_CAPABILITY_LEN = 128;
const DESKTOP_ENDPOINT_PATH = '/agent';

export type LinkErrorCode =
  | 'empty'
  | 'unsupported-scheme'
  | 'desktop-endpoint'
  | 'no-capability'
  | 'bad-capability';

export class LinkError extends Error {
  constructor(
    readonly code: LinkErrorCode,
    message: string,
  ) {
    super(message);
    this.name = 'LinkError';
  }
}

export interface Target {
  /**
   * true 表示链接里带 `/c/<凭据>/` 段，API 路径要补这个前缀。
   *
   * 注意它**不等于**「走公网网关」：局域网链接同样带凭据段。接入类型
   * 看 {@link endpointKind}，不要把两个概念混用。
   */
  gateway: boolean;
  /** HTTP 基址（origin），无尾斜杠。 */
  base: string;
  /** 配对码；旧版无凭据直连时为空串。 */
  capability: string;
}

/** EndpointKind 是接入路径的类型：同一台桌面的两条路。 */
export type EndpointKind = 'lan' | 'gateway';

/**
 * endpointKind 判断一条地址是局域网还是公网网关。
 *
 * 只看主机名：私网/回环/.local 视为局域网，其余视为网关。不按端口判断，
 * 因为自建网关也常用显式端口；校园网里用公网段的桌面会被归到网关，
 * 只是展示与偏好顺序不完美，不影响连接。桌面 /api/system 学到类型后
 * 会覆盖这里的推断（见 api/pairing.ts 的 PairingEndpoint.kind）。
 */
export function endpointKind(t: Target): EndpointKind {
  let u: URL;
  try {
    u = new URL(t.base);
  } catch {
    return t.gateway ? 'gateway' : 'lan';
  }
  return isLANHost(u) ? 'lan' : 'gateway';
}

/** endpointKindText 是设置页展示用的短标签。 */
export function endpointKindText(kind: EndpointKind): string {
  return kind === 'lan' ? '局域网' : '网关';
}

/** normalizeBase 把 origin 规范成无尾斜杠（学习到的地址可能带 '/'）。 */
export function normalizeBase(raw: string): string {
  return raw.trim().replace(/\/+$/, '');
}

/** targetOf 用 origin + 配对码拼一条连接目标（capability 为空即旧版直连）。 */
export function targetOf(base: string, capability: string): Target {
  const b = normalizeBase(base);
  return { gateway: capability !== '', base: b, capability };
}

/** prefix 是 API 路径前要补的段：网关 /c/<cap>，直连为空。 */
export function targetPrefix(t: Target): string {
  if (!t.gateway || !t.capability) return '';
  return CAPABILITY_PATH_PREFIX + t.capability;
}

/** persistForm 返回可直接存盘、且能被 parseLink 读回的链接。 */
export function targetPersistForm(t: Target): string {
  if (!t.gateway || !t.capability) return t.base;
  return t.base + CAPABILITY_PATH_PREFIX + t.capability + '/';
}

/** targetLabel 是设置页/未配对页展示用的人读描述。 */
export function targetLabel(t: Target): string {
  return targetLabelOf(t.base, endpointKind(t));
}

/**
 * targetLabelOf 按记录里的接入类型生成标签。
 *
 * 地址簿里学到的 kind 是桌面 /api/system 明确告知的，比按主机名推断可靠
 * （例如 198.18.x 这类代理/VPN 网段会被推断成网关，实际是局域网候选）。
 */
export function targetLabelOf(base: string, kind: EndpointKind): string {
  return endpointKindText(kind) + ' · ' + hostOf(base);
}

function hostOf(raw: string): string {
  try {
    return new URL(raw).host || raw;
  } catch {
    return raw;
  }
}

/**
 * parseLink 解析用户粘贴的配对链接。
 *
 * 接受：`https://host/c/<cap>/`（含/不含尾斜杠、带 hash 或 query）、
 * `http://ip:port` 直连，以及误粘的 `wss://host/agent`（专门报错）。
 */
export function parseLink(raw: string): Target {
  let s = raw.trim();
  if (!s) throw new LinkError('empty', '请先粘贴配对链接');

  // 微信/邮件客户端有时把链接包进尖括号或引号。
  s = trimChars(s, '<>"\'');
  s = normalizeFullWidthPunct(s);

  // 从聊天记录复制时常带换行：只取第一行。
  const nl = s.search(/[\r\n]/);
  if (nl >= 0) s = s.slice(0, nl);

  // 手输时键盘会在标点后插空格（`http: //host: 5735`）。
  s = joinURLFragments(s.split(/\s+/).filter(Boolean));
  if (!s) throw new LinkError('empty', '请先粘贴配对链接');

  // 误粘桌面控制端点的处理：换算成 https 再判断路径，
  // 与内部 remotehost 的网关地址换算规则一致（同域按路径分流）。
  let wasWS = false;
  const lower = s.toLowerCase();
  if (lower.startsWith('wss://')) {
    s = 'https://' + s.slice('wss://'.length);
    wasWS = true;
  } else if (lower.startsWith('ws://')) {
    s = 'http://' + s.slice('ws://'.length);
    wasWS = true;
  }

  // 先自己检查 host：JS 的 URL 会把 `https:///c/x` 解析成 host "c"，
  // 而 Go 的 url.Parse 给出空 host。为了给用户一致的「缺少主机名」提示，
  // 不让运行时差异决定错误分类。
  const hostMatch = /^https?:\/\/([^/?#]*)/i.exec(s);
  if (!hostMatch || !hostMatch[1]) {
    throw new LinkError('unsupported-scheme', '链接里缺少主机名');
  }

  let u: URL;
  try {
    u = new URL(s);
  } catch {
    throw new LinkError('unsupported-scheme', '链接要以 http:// 或 https:// 开头');
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') {
    throw new LinkError('unsupported-scheme', '链接要以 http:// 或 https:// 开头');
  }
  if (!u.host) {
    throw new LinkError('unsupported-scheme', '链接里缺少主机名');
  }
  if (wasWS && u.pathname === DESKTOP_ENDPOINT_PATH) {
    throw new LinkError(
      'desktop-endpoint',
      '这是桌面侧的网关端点，不是手机配对链接。请到桌面「远程设备」里复制配对链接',
    );
  }

  const { capability, hasSegment } = capabilityFromPath(u.pathname);
  if (hasSegment && !capability) {
    throw new LinkError('bad-capability', '配对链接里的凭据段不像有效凭据，请重新复制');
  }
  if (!capability) {
    if (!looksLikeDesktop(u)) {
      throw new LinkError('no-capability', '链接里找不到 /c/<凭据>/ 段，请重新复制');
    }
    return { gateway: false, base: u.protocol + '//' + u.host, capability: '' };
  }
  return { gateway: true, base: u.protocol + '//' + u.host, capability };
}

function trimChars(s: string, chars: string): string {
  let start = 0;
  let end = s.length;
  while (start < end && chars.includes(s[start])) start++;
  while (end > start && chars.includes(s[end - 1])) end--;
  return s.slice(start, end);
}

/** 中文输入法打出的全角标点（手输链接时是常态）。 */
function normalizeFullWidthPunct(s: string): string {
  const map: Record<string, string> = {
    '：': ':',
    '／': '/',
    '．': '.',
    '。': '.',
    '？': '?',
    '＝': '=',
    '＃': '#',
    '＆': '&',
    '－': '-',
    '＿': '_',
    '％': '%',
  };
  return s.replace(/[：／．。？＝＃＆－＿％]/g, (c) => map[c] ?? c);
}

/** 把被空格切开的 URL 片段接回去；不像同一条 URL 就停止。 */
function joinURLFragments(fields: string[]): string {
  if (fields.length === 0) return '';
  let out = fields[0];
  for (const next of fields.slice(1)) {
    if (continuesURL(out, next)) {
      out += next;
      continue;
    }
    break;
  }
  return out;
}

function continuesURL(out: string, next: string): boolean {
  if (!next) return false;
  if (out.endsWith(':') || out.endsWith('/')) return true;
  if (next.startsWith('/')) return true;
  if (/^\d+$/.test(next)) return out.endsWith(':');
  return false;
}

function capabilityFromPath(pathname: string): { capability: string; hasSegment: boolean } {
  let p = pathname.startsWith('/') ? pathname : '/' + pathname;
  const idx = p.indexOf(CAPABILITY_PATH_PREFIX);
  if (idx < 0) return { capability: '', hasSegment: false };
  let rest = p.slice(idx + CAPABILITY_PATH_PREFIX.length);
  const slash = rest.indexOf('/');
  if (slash >= 0) rest = rest.slice(0, slash);
  if (!rest) return { capability: '', hasSegment: true };
  if (
    rest.length < MIN_CAPABILITY_LEN ||
    rest.length > MAX_CAPABILITY_LEN ||
    !/^[A-Za-z0-9_-]+$/.test(rest)
  ) {
    return { capability: '', hasSegment: true };
  }
  return { capability: rest, hasSegment: true };
}

/** 只有回环/私网/带端口的地址才当作局域网桌面，避免把普通网址误判成直连。 */
function looksLikeDesktop(u: URL): boolean {
  if (u.port) return true;
  return isLANHost(u);
}

/** isLANHost 判断主机名是否只可能出现在局域网（回环/私网/.local）。 */
function isLANHost(u: URL): boolean {
  const host = u.hostname.replace(/^\[|\]$/g, '');
  if (host === 'localhost' || host === '127.0.0.1' || host === '::1') return true;
  if (host.endsWith('.local')) return true;
  return isPrivateIPv4(host);
}

function isPrivateIPv4(host: string): boolean {
  const parts = host.split('.');
  if (parts.length !== 4) return false;
  const nums = parts.map((p) => (/^\d{1,3}$/.test(p) ? Number(p) : NaN));
  if (nums.some((n) => Number.isNaN(n) || n > 255)) return false;
  const [a, b] = nums;
  if (a === 10) return true;
  if (a === 172 && b >= 16 && b <= 31) return true;
  if (a === 192 && b === 168) return true;
  return false;
}
