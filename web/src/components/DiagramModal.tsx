import { useState } from 'react';
import { Dialog } from '@base-ui/react/dialog';
import { Check, Copy, Download, X } from 'lucide-react';
import { IconButton } from '../ui/primitives';

export interface DiagramModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title?: string;
  svgContent?: string;
  imageSrc?: string;
  code?: string;
}

export function DiagramModal({
  open,
  onOpenChange,
  title = '图表预览',
  svgContent,
  imageSrc,
  code,
}: DiagramModalProps) {
  const [copied, setCopied] = useState(false);

  const handleCopy = () => {
    const textToCopy = code || svgContent;
    if (!textToCopy) return;
    void navigator.clipboard.writeText(textToCopy);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  const handleDownload = () => {
    if (!svgContent && !imageSrc) return;
    const link = document.createElement('a');
    if (svgContent) {
      const blob = new Blob([svgContent], { type: 'image/svg+xml;charset=utf-8' });
      link.href = URL.createObjectURL(blob);
      link.download = `${title.toLowerCase().replace(/[^a-z0-9_-]/g, '_') || 'diagram'}.svg`;
    } else if (imageSrc) {
      link.href = imageSrc;
      link.download = 'image';
    }
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
  };

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Backdrop className="ui-dialog-backdrop md-diagram-backdrop" />
        <Dialog.Popup className="md-diagram-popup">
          <div className="md-diagram-popup__header">
            <Dialog.Title className="md-diagram-popup__title">{title}</Dialog.Title>
            <div className="md-diagram-popup__actions">
              {(code || svgContent) && (
                <IconButton
                  label={copied ? '已复制代码' : '复制代码'}
                  onClick={handleCopy}
                >
                  {copied ? <Check size={14} /> : <Copy size={14} />}
                </IconButton>
              )}
              {(svgContent || imageSrc) && (
                <IconButton label="下载图形" onClick={handleDownload}>
                  <Download size={14} />
                </IconButton>
              )}
              <IconButton label="关闭" onClick={() => onOpenChange(false)}>
                <X size={14} />
              </IconButton>
            </div>
          </div>
          <div className="md-diagram-popup__body">
            {svgContent ? (
              <div
                className="md-diagram-popup__svg"
                dangerouslySetInnerHTML={{ __html: svgContent }}
              />
            ) : imageSrc ? (
              <img src={imageSrc} alt={title} className="md-diagram-popup__img" />
            ) : null}
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
