import { useId, type CSSProperties, type ReactNode } from 'react';
import { changeLanguage, language, t } from './i18n';

interface Choice<T extends string> { value: T; label: string; accessibleLabel?: string; lang?: string }

export function SegmentedControl<T extends string>({ label, value, choices, onChange }: {
  label: string; value: T; choices: readonly Choice<T>[]; onChange: (value: T) => void;
}) {
  const name = useId();
  const style = { '--segment-count': choices.length, '--segment-index': choices.findIndex(choice => choice.value === value) } as CSSProperties;
  return <div className="segmented-control" role="radiogroup" aria-label={label} style={style}>
    {choices.map(choice => <label className="segmented-choice" key={choice.value}>
      <input type="radio" name={name} value={choice.value} checked={value === choice.value}
        aria-label={choice.accessibleLabel || choice.label} lang={choice.lang}
        onChange={() => onChange(choice.value)} />
      <span lang={choice.lang}>{choice.label}</span>
    </label>)}
  </div>;
}

export function LanguageSwitch() {
  return <div className="language-switch">
    <SegmentedControl label={t('Language')} value={language()} onChange={changeLanguage}
      choices={[
        { value: 'en', label: 'EN', accessibleLabel: 'English', lang: 'en' },
        { value: 'zh-CN', label: '中文', lang: 'zh-CN' },
      ]} />
  </div>;
}

export function SwitchField({ name, children }: { name: string; children: ReactNode }) {
  return <label className="switch-field">
    <span>{children}</span>
    <span className="switch-control">
      <input type="checkbox" role="switch" name={name} />
      <span className="switch-track" aria-hidden="true" />
    </span>
  </label>;
}
