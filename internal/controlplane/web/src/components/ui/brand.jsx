// The Jidoka mark: an andon cord hanging from its rail, drawn as a J in the text colour.
export function BrandMark({ className }) {
  return (
    <svg className={className} viewBox="0 0 32 32" fill="currentColor" aria-hidden="true" focusable="false">
      <path d="M2 4H30V8H2Z" />
      <path d="M18 8H22V20A9 9 0 0 1 4 20H8A5 5 0 0 0 18 20Z" />
      <circle cx="6" cy="20" r="4" />
    </svg>
  );
}

export function Brand() {
  return (
    <div className="brand">
      <BrandMark className="brand-mark" />
      <span className="brand-wordmark">Jidoka</span>
    </div>
  );
}
