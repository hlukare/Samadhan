"use client";

import { useState, useTransition } from "react";

import { submitFeedbackAction } from "./actions";

// CSAT capture on the public status page, shown once a complaint is resolved.
// `ref` is reserved by React, so the prop is `ref_`.
export function StatusFeedback({ ref_, phone }: { ref_: string; phone: string }) {
  const [rating, setRating] = useState(0);
  const [comment, setComment] = useState("");
  const [done, setDone] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [pending, start] = useTransition();

  if (done) {
    return (
      <p className="mt-4 text-sm font-medium text-success">
        Thank you for your feedback.
      </p>
    );
  }

  return (
    <div className="mt-4 rounded-lg border border-border bg-card p-4">
      <p className="text-sm font-medium text-foreground">
        How satisfied are you with the resolution?
      </p>
      <div className="mt-2 flex gap-1 text-2xl leading-none">
        {[1, 2, 3, 4, 5].map((n) => (
          <button
            key={n}
            type="button"
            onClick={() => setRating(n)}
            aria-label={`${n} star${n > 1 ? "s" : ""}`}
            className={n <= rating ? "text-warning" : "text-muted-foreground/30"}
          >
            ★
          </button>
        ))}
      </div>
      <textarea
        value={comment}
        onChange={(e) => setComment(e.target.value)}
        rows={2}
        placeholder="Comments (optional)"
        className="mt-2 w-full rounded-md border border-input bg-background px-2 py-1 text-sm"
      />
      {error ? <p className="mt-1 text-xs text-destructive">{error}</p> : null}
      <button
        type="button"
        disabled={!rating || pending}
        onClick={() =>
          start(async () => {
            const res = await submitFeedbackAction(ref_, phone, rating, comment);
            if (res.ok) setDone(true);
            else setError(res.message);
          })
        }
        className="mt-2 rounded-md bg-primary px-3 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90 disabled:opacity-60"
      >
        Submit feedback
      </button>
    </div>
  );
}
