import { ProductAvatar } from '../../ui/ProductAvatar';

const SUGGESTIONS = [
  '梳理一下当前代码库的结构',
  '帮我排查一个报错',
  '实现一个小改动',
  '检查最近的改动',
];

interface WelcomeProps {
  onPick: (prompt: string) => void;
}

export function Welcome({ onPick }: WelcomeProps) {
  return (
    <div className="chat-welcome">
      <div className="chat-welcome__identity">
        <ProductAvatar size={64} />
        <h2 className="chat-welcome__title">CoFellow</h2>
        <p className="chat-welcome__desc">
          有什么要一起做的？我可以读代码、跑命令、改文件。
        </p>
      </div>
      <div className="chat-prompts">
        {SUGGESTIONS.map((prompt) => (
          <button
            className="chat-prompt"
            key={prompt}
            type="button"
            onClick={() => onPick(prompt)}
          >
            {prompt}
          </button>
        ))}
      </div>
    </div>
  );
}
