import type { ReactNode } from 'react';
import { actionIcon, type ActionIcon } from './icons.js';

export function EmptyState({
  icon,
  title,
  description,
  action,
  compact = false,
  className = '',
}: {
  icon?: ActionIcon;
  title: string;
  description?: string;
  action?: ReactNode;
  compact?: boolean;
  className?: string;
}) {
  return <div className={`empty empty-state${compact ? ' is-compact' : ''}${className ? ` ${className}` : ''}`}>
    {icon && <span className="empty-state-icon" aria-hidden="true">{actionIcon(icon)}</span>}
    <h3>{title}</h3>
    {description && <p>{description}</p>}
    {action && <div className="empty-state-actions">{action}</div>}
  </div>;
}

export function SkeletonRows({ count = 4, label }: { count?: number; label?: string }) {
  return <div className="skeleton-rows" role="status" aria-busy="true" aria-label={label}>
    {label && <span className="sr-only">{label}</span>}
    {Array.from({ length: count }, (_, idx) => <div key={idx} className="skeleton-row" aria-hidden="true">
      <span className="skeleton-block skeleton-icon" />
      <div className="skeleton-row-body">
        <span className="skeleton-block skeleton-title" />
        <span className="skeleton-block skeleton-meta" />
      </div>
      <span className="skeleton-block skeleton-pill" />
    </div>)}
  </div>;
}
