import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { actionIcon } from './icons';
import { t } from './i18n';

export interface PreviewImage { index: number; url: string }

function Thumbnail({ image, title }: { image: PreviewImage; title: string }) {
  const [failed, setFailed] = useState(false);
  return <>
    <img src={image.url} alt={t`Preview ${image.index} from ${title}`} loading="lazy"
      hidden={failed} onError={() => setFailed(true)} />
    {failed && <span className="preview-thumbnail-error">{t('Preview unavailable')}<span>{t('Open to retry')}</span></span>}
  </>;
}

function EnlargedImage({ image, title }: { image: PreviewImage; title: string }) {
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);
  const [attempt, setAttempt] = useState(0);
  return <>
    {loading && <p className="preview-image-status" role="status">{t('Loading…')}</p>}
    {failed && <div className="preview-image-status" role="alert">
      <p>{t('Preview image could not be loaded.')}</p>
      <button type="button" onClick={() => { setFailed(false); setLoading(true); setAttempt(attempt + 1); }}>{t('Retry')}</button>
    </div>}
    <img key={attempt} src={image.url} alt={t`Preview ${image.index} from ${title}`} hidden={failed}
      onLoad={() => setLoading(false)} onError={() => { setLoading(false); setFailed(true); }} />
  </>;
}

export function PreviewGallery({ frames, title, itemId, disabled }: {
  frames: PreviewImage[]; title: string; itemId: string; disabled: boolean;
}) {
  const [selected, setSelected] = useState<number | null>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const opener = useRef<HTMLButtonElement>(null);
  const previousButton = useRef<HTMLButtonElement>(null);
  const nextButton = useRef<HTMLButtonElement>(null);
  const gesture = useRef<{ x: number; y: number } | null>(null);
  const headingId = useId();
  const images = [...frames].sort((a, b) => a.index - b.index);
  const position = images.findIndex(image => image.index === selected);
  const image = images[position];
  const open = selected !== null;
  const move = (offset: number) => {
    const next = images[position + offset];
    if (next) setSelected(next.index);
  };

  useEffect(() => {
    if (!open) return;
    const panel = dialog.current;
    if (!panel) return;
    const root = document.documentElement;
    root.style.setProperty('--preview-scrollbar-width', `${innerWidth - root.clientWidth}px`);
    root.classList.add('preview-viewer-open');
    panel.showModal();
    return () => {
      if (panel.open) panel.close();
      root.classList.remove('preview-viewer-open');
      root.style.removeProperty('--preview-scrollbar-width');
      const target = opener.current;
      if (target?.isConnected && !target.disabled && target.getClientRects().length) target.focus({ preventScroll: true });
    };
  }, [open]);

  useEffect(() => {
    if (open && (!image || disabled)) setSelected(null);
  }, [open, image, disabled]);

  useEffect(() => {
    const active = document.activeElement;
    if (!open || !(active instanceof HTMLButtonElement) || !active.disabled || !dialog.current?.contains(active)) return;
    const target = position <= 0 ? nextButton.current : previousButton.current;
    if (target && !target.disabled) target.focus({ preventScroll: true });
    else dialog.current.querySelector<HTMLButtonElement>('button:not(:disabled)')?.focus({ preventScroll: true });
  }, [open, position, images.length]);

  function keydown(event: KeyboardEvent<HTMLDialogElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    if (['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) {
      event.preventDefault();
      event.stopPropagation();
      if (event.key === 'Home') setSelected(images[0]?.index ?? null);
      else if (event.key === 'End') setSelected(images.at(-1)?.index ?? null);
      else move(event.key === 'ArrowRight' ? 1 : -1);
    } else if (event.key === 'Escape') {
      event.stopPropagation();
    } else if (event.key === 'Tab') {
      const controls = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')];
      const first = controls[0], last = controls.at(-1);
      if (event.shiftKey && document.activeElement === first || !event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        (event.shiftKey ? last : first)?.focus();
      }
    }
  }

  return <>
    <div className="preview-grid" data-item-id={itemId} aria-label={t('Twelve media previews')}>
      {Array.from({ length: 12 }, (_, index) => {
        const number = index + 1, frame = images.find(image => image.index === number);
        return <div className="preview-frame" data-preview-index={number} key={number}>
          {frame ? <button type="button" className="preview-open" disabled={disabled}
            aria-label={t`Enlarge preview ${number}`} aria-haspopup="dialog"
            onClick={event => { opener.current = event.currentTarget; setSelected(number); }}>
            <Thumbnail key={frame.url} image={frame} title={title} />
          </button> : <span>{String(number).padStart(2, '0')}</span>}
        </div>;
      })}
    </div>
    <dialog ref={dialog} className="preview-viewer" aria-labelledby={headingId}
      onCancel={event => { event.preventDefault(); setSelected(null); }}
      onClose={event => { if (!event.currentTarget.open) setSelected(null); }}
      onKeyDown={keydown} onClick={event => {
        const bounds = event.currentTarget.getBoundingClientRect();
        if (event.target === event.currentTarget && (event.clientX < bounds.left || event.clientX > bounds.right ||
          event.clientY < bounds.top || event.clientY > bounds.bottom)) setSelected(null);
      }}>
      <header className="preview-viewer-heading">
        <h2 id={headingId} title={title}>{title}</h2>
        <button type="button" aria-label={t('Close preview')} autoFocus onClick={() => setSelected(null)}>{actionIcon('close')}</button>
      </header>
      <div className="preview-viewer-stage"
        onPointerDown={event => {
          gesture.current = event.pointerType === 'touch' && event.isPrimary ? { x: event.clientX, y: event.clientY } : null;
        }}
        onPointerCancel={() => { gesture.current = null; }}
        onPointerUp={event => {
          const start = gesture.current; gesture.current = null;
          if (!start) return;
          const dx = event.clientX - start.x, dy = event.clientY - start.y;
          if (Math.abs(dx) >= 50 && Math.abs(dx) > Math.abs(dy) * 1.5) move(dx < 0 ? 1 : -1);
        }}>
        {image && <EnlargedImage key={image.index} image={image} title={title} />}
      </div>
      <footer className="preview-viewer-controls">
        <button ref={previousButton} type="button" aria-label={t('Previous preview')} aria-keyshortcuts="ArrowLeft" disabled={position <= 0}
          onClick={() => move(-1)}>{actionIcon('previous')}</button>
        <span role="status" aria-live="polite">{image ? `${image.index} / 12` : ''}</span>
        <button ref={nextButton} type="button" aria-label={t('Next preview')} aria-keyshortcuts="ArrowRight" disabled={position < 0 || position >= images.length - 1}
          onClick={() => move(1)}>{actionIcon('next')}</button>
      </footer>
    </dialog>
  </>;
}
