"use client";

import { useState, useTransition } from "react";
import { useRouter } from "next/navigation";
import { Loader2, PenLine, Paperclip, X } from "lucide-react";
import { toast } from "sonner";

import { cn } from "@/lib/utils";

import {
  submitWalkInWithToast,
  uploadAttachmentAction,
  type UploadActionResult,
} from "./actions";

type AttachmentRef = {
  attachment_ref: string;
  filename: string;
  content_type: string;
  size_bytes: number;
};

// P1b — must match backend ATTACHMENT_WHITELIST_CONTENT_TYPES + the
// server-side per-item cap. Client checks are UX-only; the gateway is
// authoritative.
const CLIENT_WHITELIST = new Set([
  "text/plain",
  "image/jpeg",
  "image/png",
  "application/pdf",
  "audio/mpeg",
  "audio/wav",
  "audio/ogg",
  "audio/mp4",
]);
const CLIENT_MAX_BYTES = 10 * 1024 * 1024;

// Plain HTML form — no third-party form library — to keep the bundle slim
// and the auth surface explicit. Field validation duplicates the server's:
// it's a friendly first line, the server stays authoritative.
export function WalkInForm() {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  const [uploading, setUploading] = useState(false);
  const [phone, setPhone] = useState("");
  const [email, setEmail] = useState("");
  const [account, setAccount] = useState("");
  const [name, setName] = useState("");
  const [branchCode, setBranchCode] = useState("");
  const [language, setLanguage] = useState("en-IN");
  const [text, setText] = useState("");
  const [attachments, setAttachments] = useState<AttachmentRef[]>([]);

  const hasIdentity = Boolean(
    phone.trim() || email.trim() || account.trim(),
  );
  const ready = hasIdentity && text.trim().length > 0;

  const reset = () => {
    setPhone("");
    setEmail("");
    setAccount("");
    setName("");
    setBranchCode("");
    setText("");
    setAttachments([]);
  };

  const handleFiles = (files: FileList | null) => {
    if (!files || files.length === 0) return;
    const queue: File[] = [];
    for (const f of Array.from(files)) {
      if (!CLIENT_WHITELIST.has(f.type)) {
        toast.error(`${f.name}: type ${f.type || "unknown"} not allowed`);
        continue;
      }
      if (f.size > CLIENT_MAX_BYTES) {
        toast.error(`${f.name}: exceeds 10 MB cap`);
        continue;
      }
      queue.push(f);
    }
    if (queue.length === 0) return;
    setUploading(true);
    void Promise.all(
      queue.map(async (file) => {
        const form = new FormData();
        form.append("file", file, file.name);
        const res = (await uploadAttachmentAction(form)) as UploadActionResult;
        if (res.ok) {
          setAttachments((prev) => [...prev, res.ref]);
          toast.success(`Attached ${file.name}`);
        } else {
          toast.error(`${file.name}: ${res.message}`);
        }
      }),
    ).finally(() => setUploading(false));
  };

  const removeAttachment = (ref: string) => {
    setAttachments((prev) => prev.filter((a) => a.attachment_ref !== ref));
  };

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (!ready) return;
        startTransition(async () => {
          const res = await submitWalkInWithToast({
            customer: {
              phone: phone.trim() || undefined,
              email: email.trim() || undefined,
              account_number: account.trim() || undefined,
              name: name.trim() || undefined,
            },
            complaint_text: text.trim(),
            language,
            branch_code: branchCode.trim() || undefined,
            attachments: attachments.length
              ? attachments.map(({ attachment_ref, filename, content_type }) => ({
                  attachment_ref,
                  filename,
                  content_type,
                }))
              : undefined,
          });
          if (res.ok) {
            toast.success(res.message);
            reset();
            router.push("/tickets");
          } else {
            toast.error(res.message);
          }
        });
      }}
      className="space-y-4"
    >
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <Field
          label="Phone"
          hint="Customer's primary phone (e.g. 919876500001)"
          value={phone}
          onChange={setPhone}
          autoFocus
        />
        <Field
          label="Email"
          type="email"
          hint="Optional"
          value={email}
          onChange={setEmail}
        />
        <Field
          label="Account number"
          hint="Optional"
          value={account}
          onChange={setAccount}
        />
        <Field
          label="Customer name"
          hint="Optional — for display"
          value={name}
          onChange={setName}
        />
        <Field
          label="Branch code"
          hint="e.g. MUM-001"
          value={branchCode}
          onChange={setBranchCode}
        />
        <Field
          label="Language"
          hint="ISO code (en-IN, hi-IN, mr-IN, ...)"
          value={language}
          onChange={setLanguage}
        />
      </div>

      <div className="space-y-1">
        <label className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
          Complaint text
        </label>
        <textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          required
          rows={6}
          placeholder="Type the customer's complaint in their words. Triage runs on this text."
          className="w-full rounded-md border border-input bg-background px-3 py-2 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring"
        />
        {!hasIdentity ? (
          <p className="text-2xs text-destructive">
            At least one of phone / email / account number is required.
          </p>
        ) : null}
      </div>

      <div className="space-y-2">
        <div className="flex items-center justify-between">
          <label className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
            Attachments
          </label>
          <p className="text-2xs text-muted-foreground">
            PDF · JPG · PNG · TXT · MP3/WAV/OGG/M4A · max 10 MB each
          </p>
        </div>
        <div className="flex items-center gap-3">
          <label
            className={cn(
              "inline-flex cursor-pointer items-center gap-2 rounded-md border border-dashed border-input bg-background px-3 py-1.5 text-xs font-medium text-foreground hover:bg-surface-muted",
              (pending || uploading) && "pointer-events-none opacity-60",
            )}
          >
            {uploading ? (
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
            ) : (
              <Paperclip className="h-3.5 w-3.5" />
            )}
            {uploading ? "Uploading…" : "Add files"}
            <input
              type="file"
              multiple
              className="sr-only"
              accept="text/plain,image/jpeg,image/png,application/pdf,audio/mpeg,audio/wav,audio/ogg,audio/mp4"
              onChange={(e) => {
                handleFiles(e.target.files);
                e.target.value = ""; // allow reselecting the same file
              }}
            />
          </label>
        </div>
        {attachments.length > 0 ? (
          <ul className="space-y-1">
            {attachments.map((a) => (
              <li
                key={a.attachment_ref}
                className="flex items-center justify-between gap-2 rounded-md border border-input bg-surface-muted/40 px-2 py-1 text-2xs"
              >
                <span className="truncate" title={a.filename}>
                  {a.filename}
                  <span className="ml-1 text-muted-foreground">
                    · {a.content_type} · {formatBytes(a.size_bytes)}
                  </span>
                </span>
                <button
                  type="button"
                  onClick={() => removeAttachment(a.attachment_ref)}
                  disabled={pending}
                  className="rounded p-0.5 text-muted-foreground hover:bg-background hover:text-foreground disabled:opacity-60"
                  aria-label={`Remove ${a.filename}`}
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </li>
            ))}
          </ul>
        ) : null}
      </div>

      <div className="flex items-center justify-end gap-3">
        <button
          type="button"
          onClick={reset}
          disabled={pending}
          className="rounded-md border border-input bg-background px-3 py-1.5 text-xs font-medium text-foreground hover:bg-surface-muted disabled:opacity-60"
        >
          Clear
        </button>
        <button
          type="submit"
          disabled={!ready || pending || uploading}
          className={cn(
            "inline-flex items-center gap-2 rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground transition-colors hover:opacity-90 disabled:opacity-60",
          )}
        >
          {pending ? (
            <>
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              Recording…
            </>
          ) : (
            <>
              <PenLine className="h-3.5 w-3.5" />
              Record walk-in
            </>
          )}
        </button>
      </div>
    </form>
  );
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

function Field({
  label,
  hint,
  value,
  onChange,
  type = "text",
  autoFocus,
}: {
  label: string;
  hint?: string;
  value: string;
  onChange: (v: string) => void;
  type?: string;
  autoFocus?: boolean;
}) {
  return (
    <div className="space-y-1">
      <label className="text-2xs font-medium uppercase tracking-wider text-muted-foreground">
        {label}
      </label>
      <input
        type={type}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoFocus={autoFocus}
        className="w-full rounded-md border border-input bg-background px-3 py-1.5 text-sm text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-2 focus:ring-ring"
      />
      {hint ? (
        <p className="text-2xs text-muted-foreground">{hint}</p>
      ) : null}
    </div>
  );
}
