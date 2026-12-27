import type { MouseEvent } from "react";
import { invoke } from "@tauri-apps/api/core";
import type { Messages } from "../i18n";

function isTauriRuntime(): boolean {
  return typeof window !== "undefined" && "__TAURI_INTERNALS__" in window;
}

export function handleTitlebarMouseDown(
  e: MouseEvent<HTMLElement>,
  onMaximizedChange: (max: boolean) => void
) {
  if (e.button !== 0) return;
  const target = e.target as HTMLElement | null;
  if (
    target?.closest(
      "button, a, input, select, textarea, [data-no-drag], [data-resize], .dd-node-copyable"
    )
  ) {
    return;
  }
  if (!isTauriRuntime()) return;
  e.preventDefault();
  if (e.detail === 2) {
    void invoke<boolean>("window_toggle_maximize")
      .then((max) => onMaximizedChange(Boolean(max)))
      .catch(() => {});
  } else if (e.detail === 1) {
    void invoke("window_start_dragging").catch(() => {});
  }
}

export function handleTitlebarContextMenu(e: MouseEvent<HTMLElement>) {
  const target = e.target as HTMLElement | null;
  if (target?.closest("button, a, input, select, textarea")) return;
  if (!isTauriRuntime()) return;
  e.preventDefault();
  void invoke("window_system_menu").catch(() => {});
}

export function ResizeHandles() {
  const startResize = (direction: string) => (e: MouseEvent<HTMLDivElement>) => {
    if (e.button !== 0 || !isTauriRuntime()) return;
    e.preventDefault();
    e.stopPropagation();
    void invoke("window_start_resize", { direction }).catch(() => {});
  };

  return (
    <>
      <div
        className="dd-win-resize dd-win-resize-n"
        data-resize="North"
        aria-hidden="true"
        onMouseDown={startResize("North")}
      />
      <div
        className="dd-win-resize dd-win-resize-nw"
        data-resize="NorthWest"
        aria-hidden="true"
        onMouseDown={startResize("NorthWest")}
      />
      <div
        className="dd-win-resize dd-win-resize-ne"
        data-resize="NorthEast"
        aria-hidden="true"
        onMouseDown={startResize("NorthEast")}
      />
    </>
  );
}

interface WindowControlsProps {
  maximized: boolean;
  onMaximizedChange: (max: boolean) => void;
  t: Messages;
}

export function WindowControls({
  maximized,
  onMaximizedChange,
  t,
}: WindowControlsProps) {
  return (
    <div
      className="dd-win-controls"
      role="group"
      aria-label="DeskDoor"
      data-no-drag
    >
      <button
        type="button"
        className="dd-win-btn"
        aria-label={t.winMinimize}
        title={t.winMinimize}
        onClick={() => {
          if (isTauriRuntime()) {
            void invoke("window_minimize").catch(() => {});
          }
        }}
      >
        <svg width="11" height="11" viewBox="0 0 12 12" fill="none" aria-hidden="true">
          <path d="M2 6H10" stroke="currentColor" strokeWidth="1.3" strokeLinecap="square" />
        </svg>
      </button>

      <button
        type="button"
        className="dd-win-btn"
        aria-label={maximized ? t.winRestore : t.winMaximize}
        title={maximized ? t.winRestore : t.winMaximize}
        onClick={() => {
          if (isTauriRuntime()) {
            void invoke<boolean>("window_toggle_maximize")
              .then((max) => onMaximizedChange(Boolean(max)))
              .catch(() => {});
          } else {
            onMaximizedChange(!maximized);
          }
        }}
      >
        {maximized ? (
          <svg width="11" height="11" viewBox="0 0 12 12" fill="none" aria-hidden="true">
            <path d="M4 2.25H9.75V8" stroke="currentColor" strokeWidth="1.3" strokeLinecap="square" />
            <rect x="2.25" y="4" width="5.75" height="5.75" stroke="currentColor" strokeWidth="1.3" />
          </svg>
        ) : (
          <svg width="11" height="11" viewBox="0 0 12 12" fill="none" aria-hidden="true">
            <rect x="2.25" y="2.25" width="7.5" height="7.5" stroke="currentColor" strokeWidth="1.3" />
          </svg>
        )}
      </button>

      <button
        type="button"
        className="dd-win-btn dd-win-btn-close"
        aria-label={t.winClose}
        title={t.winClose}
        onClick={() => {
          if (isTauriRuntime()) {
            void invoke("window_close").catch(() => {});
          }
        }}
      >
        <svg width="11" height="11" viewBox="0 0 12 12" fill="none" aria-hidden="true">
          <path d="M2.5 2.5L9.5 9.5M9.5 2.5L2.5 9.5" stroke="currentColor" strokeWidth="1.3" strokeLinecap="square" />
        </svg>
      </button>
    </div>
  );
}
