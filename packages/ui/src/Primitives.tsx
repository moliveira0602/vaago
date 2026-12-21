import type { ReactNode } from "react";

export interface TimeSlotChipProps {
  label: string;
  selected?: boolean;
  disabled?: boolean;
  onClick?: () => void;
}

export function TimeSlotChip({
  label,
  selected = false,
  disabled = false,
  onClick,
}: TimeSlotChipProps) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      className={[
        "tabular-nums flex min-h-[44px] items-center justify-center rounded-[12px] border px-3 text-[15px] font-medium transition-all",
        selected
          ? "border-[var(--color-primary)] bg-[var(--color-accent)] text-[var(--color-on-accent)] font-semibold"
          : "border-[var(--color-border)] bg-[var(--color-surface)] text-[var(--color-text-primary)] hover:border-[var(--color-primary)]/50",
        "disabled:opacity-40 disabled:pointer-events-none",
      ].join(" ")}
    >
      {label}
    </button>
  );
}

export interface SegmentedOption<T extends string> {
  value: T;
  label: string;
}

export function SegmentedControl<T extends string>({
  options,
  value,
  onChange,
}: {
  options: Array<SegmentedOption<T>>;
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <div
      role="tablist"
      className="inline-flex w-full rounded-[12px] bg-[var(--color-surface-secondary)] p-1"
    >
      {options.map((opt) => {
        const active = opt.value === value;
        return (
          <button
            key={opt.value}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(opt.value)}
            className={[
              "min-h-[40px] flex-1 rounded-[10px] px-3 text-[13px] font-semibold transition-all",
              active
                ? "bg-[var(--color-surface)] text-[var(--color-text-primary)] shadow-[var(--shadow-sm)]"
                : "text-[var(--color-text-secondary)] hover:text-[var(--color-text-primary)]",
            ].join(" ")}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}

export function Avatar({
  src,
  name,
  size = "md",
}: {
  src?: string;
  name: string;
  size?: "sm" | "md" | "lg";
}) {
  const sizeClass =
    size === "sm" ? "h-9 w-9 text-[12px]" : size === "lg" ? "h-14 w-14 text-[17px]" : "h-11 w-11 text-[14px]";
  const initials = name
    .split(" ")
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0]?.toUpperCase() ?? "")
    .join("");

  if (src) {
    return (
      <img
        src={src}
        alt={name}
        className={`${sizeClass} rounded-full object-cover border border-[var(--color-border)]`}
      />
    );
  }

  return (
    <div
      aria-label={name}
      className={`${sizeClass} flex shrink-0 items-center justify-center rounded-full bg-[var(--color-primary-light)] font-semibold text-[var(--color-primary)]`}
    >
      {initials || "?"}
    </div>
  );
}

export function StatusBadge({
  tone = "neutral",
  children,
}: {
  tone?: "neutral" | "success" | "warning" | "error" | "primary";
  children: ReactNode;
}) {
  const toneClasses: Record<typeof tone, string> = {
    neutral: "bg-[var(--color-surface-secondary)] text-[var(--color-text-secondary)]",
    success: "bg-[var(--color-success)]/12 text-[var(--color-success)]",
    warning: "bg-[var(--color-warning)]/15 text-[var(--color-warning)]",
    error: "bg-[var(--color-error)]/12 text-[var(--color-error)]",
    primary: "bg-[var(--color-primary-light)] text-[var(--color-primary)]",
  };
  return (
    <span
      className={`inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-[12px] font-semibold ${toneClasses[tone]}`}
    >
      {children}
    </span>
  );
}

export function Skeleton({ className = "h-5 w-full" }: { className?: string }) {
  return (
    <div
      aria-hidden="true"
      className={`animate-pulse rounded-[10px] bg-[var(--color-surface-secondary)] ${className}`}
    />
  );
}

export function EmptyState({
  icon,
  title,
  description,
  action,
}: {
  icon?: ReactNode;
  title: string;
  description: string;
  action?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center justify-center rounded-[20px] bg-[var(--color-surface)] shadow-[var(--shadow-sm)] px-6 py-10 text-center">
      {icon ? (
        <div className="mb-3 flex h-12 w-12 items-center justify-center rounded-full bg-[var(--color-surface-secondary)] text-[var(--color-text-secondary)]">
          {icon}
        </div>
      ) : null}
      <h3 className="text-[16px] font-semibold text-[var(--color-text-primary)]">{title}</h3>
      <p className="mt-1 max-w-xs text-[14px] text-[var(--color-text-secondary)]">{description}</p>
      {action ? <div className="mt-5 w-full max-w-xs">{action}</div> : null}
    </div>
  );
}
