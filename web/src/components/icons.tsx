import type { Component } from "solid-js";

/** Hand-authored inline SVG icons, one stroke/weight family, no icon library. */

export const CloseIcon: Component<{ size?: number }> = (props) => {
  const size = props.size ?? 12;
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 12 12"
      fill="none"
      stroke="currentColor"
      stroke-width="1.6"
      stroke-linecap="round"
      aria-hidden="true"
    >
      <path d="M2 2l8 8M10 2l-8 8" />
    </svg>
  );
};

export const DragIcon: Component<{ size?: number }> = (props) => {
  const size = props.size ?? 12;
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 12 12"
      fill="currentColor"
      aria-hidden="true"
    >
      <circle cx="3" cy="2.5" r="1.3" />
      <circle cx="9" cy="2.5" r="1.3" />
      <circle cx="3" cy="6" r="1.3" />
      <circle cx="9" cy="6" r="1.3" />
      <circle cx="3" cy="9.5" r="1.3" />
      <circle cx="9" cy="9.5" r="1.3" />
    </svg>
  );
};

export const PencilIcon: Component = () => (
  <svg
    width="13"
    height="13"
    viewBox="0 0 16 16"
    fill="none"
    stroke="currentColor"
    stroke-width="1.3"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <path d="m3 10.9 7.7-7.7a1.45 1.45 0 0 1 2.1 2.1L5.1 13l-2.7.6L3 10.9Z" />
    <path d="m9.8 4.1 2.1 2.1" />
  </svg>
);
