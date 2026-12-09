import { Minus, Plus, RotateCcw } from 'lucide-react';
import { useAppStore } from '../../store/useAppStore';
import {
  CHAT_FONT_MAX,
  CHAT_FONT_MIN,
  CODE_FONT_MAX,
  CODE_FONT_MIN,
  themeModeLabel,
  type ThemeMode,
} from '@shared/preferences';

const THEME_MODES: ThemeMode[] = ['system', 'light', 'dark'];

/**
 * AppearanceSection 是「外观」设置：主题模式 + 正文字号 + 代码字号。
 *
 * 与手机端（mobile/app/settings/appearance.tsx）同口径：字号范围、步进与
 * 归一化规则来自 shared/preferences.ts，两端调到的大小与边界完全一致。
 *
 * 主题模式有三个选项而侧栏那个按钮只有两态切换：那个按钮是快捷入口
 * （深/浅互切），这里是完整语义（含「跟随系统」）。两者共存是有意的——
 * 快捷入口不该逼用户先想「我现在是跟随系统还是手选」。
 */
export function AppearanceSection() {
  const prefs = useAppStore((s) => s.prefs);
  const setThemeMode = useAppStore((s) => s.setThemeMode);
  const setChatFontSize = useAppStore((s) => s.setChatFontSize);
  const setCodeFontSize = useAppStore((s) => s.setCodeFontSize);
  const resetAppearance = useAppStore((s) => s.resetAppearance);

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 18 }}>
      {/* 主题模式 */}
      <div>
        <div style={rowLabelStyle}>主题</div>
        <div style={{ display: 'flex', gap: 6, marginTop: 8 }}>
          {THEME_MODES.map((mode) => (
            <button
              className="ui-button ui-button--ghost ui-button--sm"
              data-active={prefs.themeMode === mode || undefined}
              key={mode}
              onClick={() => setThemeMode(mode)}
              style={
                prefs.themeMode === mode
                  ? { borderColor: 'var(--color-primary)', color: 'var(--color-text)' }
                  : undefined
              }
              type="button"
            >
              {themeModeLabel(mode)}
            </button>
          ))}
        </div>
      </div>

      {/* 正文字号 */}
      <FontStepper
        hint="聊天正文与 Markdown 的字号"
        label="正文字号"
        max={CHAT_FONT_MAX}
        min={CHAT_FONT_MIN}
        onChange={setChatFontSize}
        step={1}
        value={prefs.chatFontSize}
      />

      {/* 代码字号 */}
      <FontStepper
        hint="代码块与终端输出的字号，支持 0.5 步进"
        label="代码字号"
        max={CODE_FONT_MAX}
        min={CODE_FONT_MIN}
        onChange={setCodeFontSize}
        step={0.5}
        value={prefs.codeFontSize}
      />

      {/* 预览 */}
      <div
        style={{
          padding: 12,
          borderRadius: 'var(--radius-md)',
          background: 'var(--color-fill-quaternary)',
        }}
      >
        <div style={{ fontSize: 'var(--chat-font-size)', lineHeight: 1.7 }}>
          预览：这段文字会按正文字号显示，用来确认观感是否合适。
        </div>
        <pre
          style={{
            margin: '8px 0 0',
            padding: 10,
            borderRadius: 'var(--radius-sm)',
            background: 'var(--color-bg-container)',
            fontFamily: 'var(--font-mono)',
            fontSize: 'var(--code-font-size)',
            lineHeight: 1.6,
            overflowX: 'auto',
          }}
        >
          {`// 代码字号独立可调\nconst answer = 42;`}
        </pre>
      </div>

      <div>
        <button
          className="ui-button ui-button--ghost ui-button--sm"
          onClick={resetAppearance}
          type="button"
        >
          <RotateCcw size={13} />
          <span style={{ marginLeft: 5 }}>恢复默认外观</span>
        </button>
      </div>
    </div>
  );
}

/** FontStepper 是「减小 / 数值 / 增大」三件套，与手机端同形。 */
function FontStepper({
  label,
  hint,
  value,
  min,
  max,
  step,
  onChange,
}: {
  label: string;
  hint: string;
  value: number;
  min: number;
  max: number;
  step: number;
  onChange: (next: number) => void;
}) {
  const dec = () => onChange(value - step);
  const inc = () => onChange(value + step);
  return (
    <div>
      <div style={{ display: 'flex', alignItems: 'baseline', gap: 8 }}>
        <span style={rowLabelStyle}>{label}</span>
        <span style={{ flex: 1, fontSize: 11, color: 'var(--color-text-tertiary)' }}>{hint}</span>
      </div>
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginTop: 8 }}>
        <button
          aria-label={`减小${label}`}
          className="ui-button ui-button--ghost ui-button--sm"
          disabled={value <= min}
          onClick={dec}
          type="button"
        >
          <Minus size={13} />
        </button>
        <span
          style={{
            minWidth: 56,
            textAlign: 'center',
            fontSize: 13,
            fontVariantNumeric: 'tabular-nums',
          }}
        >
          {value} px
        </span>
        <button
          aria-label={`增大${label}`}
          className="ui-button ui-button--ghost ui-button--sm"
          disabled={value >= max}
          onClick={inc}
          type="button"
        >
          <Plus size={13} />
        </button>
      </div>
    </div>
  );
}

const rowLabelStyle: React.CSSProperties = {
  fontSize: 13,
  fontWeight: 500,
  color: 'var(--color-text)',
};
