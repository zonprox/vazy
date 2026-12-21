export function VazyMark() {
  return (
    <svg
      viewBox="0 0 28 28"
      fill="none"
      aria-hidden="true"
      className="size-6 text-foreground"
    >
      <rect
        x="2"
        y="2"
        width="24"
        height="24"
        rx="7"
        stroke="currentColor"
        strokeWidth="2"
      />
      <path
        d="M8.5 9.5L14 19.5L19.5 9.5"
        stroke="currentColor"
        strokeWidth="2.2"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <circle cx="20.5" cy="7.5" r="2" fill="var(--brand)" />
    </svg>
  );
}
