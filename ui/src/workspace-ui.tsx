import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { api, cx, go, offline, Refused } from "./lib";

type Resource<T> = { data?: T; message?: string; refresh: () => void; replace: (data: T) => void };

// Ignore a slow response after navigation or an intervening mutation.
export function useResource<T>(path: string, interval = 0): Resource<T> {
  const [entry, set] = useState<{ path: string; data?: T; message?: string }>({ path: "" });
  const seq = useRef(0);
  const refresh = async () => {
    if (!path) return;
    const id = ++seq.current;
    try {
      const data = await api.get<T>(path);
      if (seq.current === id) set({ path, data });
    } catch (e) {
      if (seq.current === id)
        set({
          path,
          message: offline(e)
            ? "You’re offline. Reconnect to see this work."
            : e instanceof Refused
              ? e.message
              : "Couldn’t load this work.",
        });
    }
  };
  useEffect(() => {
    refresh();
    const visible = () => {
      if (!document.hidden) refresh();
    };
    const timer = interval ? setInterval(visible, interval) : undefined;
    if (interval) window.addEventListener("focus", visible);
    return () => {
      seq.current++;
      clearInterval(timer);
      window.removeEventListener("focus", visible);
    };
  }, [path, interval]);
  return {
    data: entry.path === path ? entry.data : undefined,
    message: entry.path === path ? entry.message : undefined,
    refresh,
    replace: (data: T) => {
      seq.current++;
      set({ path, data });
    },
  };
}
export function Loading({ source }: { source: Pick<Resource<unknown>, "message" | "refresh"> }) {
  return source.message ? (
    <div role="alert" class="work-empty">
      <p>{source.message}</p>
      <button type="button" class="btn" onClick={source.refresh}>
        Try again
      </button>
    </div>
  ) : (
    <p role="status" class="quiet">
      Loading…
    </p>
  );
}
export function Route({
  to,
  children,
  label,
  title,
  cls,
  current,
  close,
}: {
  to: string;
  children: ComponentChildren;
  label?: string;
  title?: string;
  cls?: string;
  current?: boolean;
  close?: () => void;
}) {
  return (
    <a
      href={to}
      class={cls}
      aria-label={label}
      title={title}
      aria-current={current ? "page" : undefined}
      onClick={(e) => {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
        e.preventDefault();
        close?.();
        go(to);
      }}
    >
      {children}
    </a>
  );
}
export function Heading({
  title,
  children,
  back,
  label,
}: {
  title: string;
  children?: ComponentChildren;
  back?: string;
  label?: string;
}) {
  return (
    <header class="work-heading">
      {back && (
        <Route cls="work-crumb" to={back}>
          {label}
        </Route>
      )}
      <div class="work-row">
        <h1>{title}</h1>
        {children}
      </div>
    </header>
  );
}
export function State({ value }: { value: string }) {
  const name: Record<string, string> = {
    PASS: "Passed",
    REVIEW: "Needs review",
    FAIL: "Failed",
    verified: "Verified",
    ready: "Ready",
    blocked: "Decision needed",
    review: "Awaiting review",
    stale: "Out of date",
    claimed: "In progress",
    waiting: "Waiting",
  };
  return <span class={cx("work-state", "is-" + value.toLowerCase())}>{name[value] || value}</span>;
}
export const dateOf = (value: string) =>
  new Date(value).toLocaleString(undefined, {
    year: "numeric",
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
  });
export function Field({
  name,
  label,
  value,
  onInput,
  placeholder,
  required = false,
  multi = false,
  rows = 3,
  type = "text",
}: {
  name: string;
  label: string;
  value: string;
  onInput: (v: string) => void;
  placeholder?: string;
  required?: boolean;
  multi?: boolean;
  rows?: number;
  type?: "text" | "url";
}) {
  const props = { name, "aria-label": label, value, placeholder, required };
  return (
    <label>
      {label}
      {multi ? (
        <textarea {...props} rows={rows} onInput={(e) => onInput(e.currentTarget.value)} />
      ) : type === "url" ? (
        <input {...props} type="url" onInput={(e) => onInput(e.currentTarget.value)} />
      ) : (
        <input {...props} type="text" onInput={(e) => onInput(e.currentTarget.value)} />
      )}
    </label>
  );
}
export function Select({
  name,
  label,
  value,
  onChange,
  children,
  required = false,
}: {
  name: string;
  label: string;
  value: string;
  onChange: (v: string) => void;
  children: ComponentChildren;
  required?: boolean;
}) {
  return (
    <label>
      {label}
      <select
        name={name}
        aria-label={label}
        value={value}
        required={required}
        onChange={(e) => onChange(e.currentTarget.value)}
      >
        {children}
      </select>
    </label>
  );
}
