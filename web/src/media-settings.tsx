import { t } from './i18n';
import type { Configuration } from './types';

export function mediaSettings(config: Configuration) {
  return {
    MediaDirectories: (config.MediaDirectories ?? []).map(directory => ({ ...directory })),
    DefaultMediaDirectory: config.DefaultMediaDirectory ?? '',
  };
}

export type MediaSettings = ReturnType<typeof mediaSettings>;

export function sameMediaSettings(left: Configuration, right: Configuration): boolean {
  return JSON.stringify(mediaSettings(left)) === JSON.stringify(mediaSettings(right));
}

export function MediaDirectorySettings({ value, onChange }: {
  value: MediaSettings;
  onChange: (value: MediaSettings, focus?: number) => void;
}) {
  return <>
    <div className="media-directory-list">
      {value.MediaDirectories.map((directory, index) => <div className="media-directory-row" key={index}>
        <label htmlFor={`media-name-${index}`}>{t('Location name')}
          <input id={`media-name-${index}`} value={directory.Name} required onChange={event => onChange({
            ...value, MediaDirectories: value.MediaDirectories.map((item, i) => i === index ? { ...item, Name: event.target.value } : item),
          })} />
        </label>
        <label htmlFor={`media-path-${index}`}>{t('Absolute server folder path')}
          <input id={`media-path-${index}`} value={directory.Path} required onChange={event => onChange({
            MediaDirectories: value.MediaDirectories.map((item, i) => i === index ? { ...item, Path: event.target.value } : item),
            DefaultMediaDirectory: directory.Path && directory.Path === value.DefaultMediaDirectory ? event.target.value : value.DefaultMediaDirectory,
          })} />
        </label>
        <label className="media-directory-default">
          <input type="radio" name="media-default" required disabled={!directory.Path}
            checked={!!directory.Path && directory.Path === value.DefaultMediaDirectory}
            onChange={() => onChange({ ...value, DefaultMediaDirectory: directory.Path })}
            aria-label={t('Default library folder: {0}', directory.Name || t('Location {0}', index + 1))} />
          {t('Default library folder')}
        </label>
        <button type="button" className="small secondary" aria-label={t('Remove location {0}', directory.Name || t('Location {0}', index + 1))}
          onClick={() => onChange({
            MediaDirectories: value.MediaDirectories.filter((_, i) => i !== index),
            DefaultMediaDirectory: directory.Path === value.DefaultMediaDirectory ? '' : value.DefaultMediaDirectory,
          }, index)}>{t('Remove')}</button>
      </div>)}
    </div>
    {!value.MediaDirectories.length && <p className="muted">{t('No media locations. Add a location to import organized media; downloads remain available in Files & downloads.')}</p>}
    <button id="add-media-directory" type="button" className="small" onClick={() => onChange({
      ...value, MediaDirectories: [...value.MediaDirectories, { Name: '', Path: '' }],
    }, value.MediaDirectories.length)}>{t('Add location')}</button>
  </>;
}
