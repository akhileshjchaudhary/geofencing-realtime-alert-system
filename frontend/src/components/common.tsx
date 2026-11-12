import type { CSSProperties, ReactNode } from 'react';
import type { GeofenceCategory } from '../api/types';
import { categoryColor, categoryLabel } from '../lib/format';

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <label className="field">
      <span className="field__label">{label}</span>
      {children}
      {hint && <span className="field__hint">{hint}</span>}
    </label>
  );
}

export function FormError({ message }: { message: string | null }) {
  if (!message) return null;
  return (
    <p className="form-error" role="alert">
      {message}
    </p>
  );
}

export function Loading({ label }: { label: string }) {
  return (
    <p className="state" role="status">
      <span className="spinner" aria-hidden="true" />
      {label}
    </p>
  );
}

export function Empty({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="state state--empty">
      <strong>{title}</strong>
      {children && <span>{children}</span>}
    </div>
  );
}

export function CategoryBadge({ category }: { category: GeofenceCategory }) {
  return (
    <span className="badge" style={{ '--badge-color': categoryColor(category) } as CSSProperties}>
      {categoryLabel(category)}
    </span>
  );
}

export function EventBadge({ type }: { type: string }) {
  return <span className={`event event--${type}`}>{type}</span>;
}
