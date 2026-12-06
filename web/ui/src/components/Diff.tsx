import { diffLines } from "../lib/rates";

export function DiffView({ unified }: { unified: string }) {
  const lines = diffLines(unified);
  if (lines.length === 0) return <p className="mute">The two versions are identical.</p>;
  return (
    <div className="diff" role="region" aria-label="Configuration diff">
      {lines.map((l, i) => (
        <div key={i} className={l.t || undefined}>
          {l.s || " "}
        </div>
      ))}
    </div>
  );
}
