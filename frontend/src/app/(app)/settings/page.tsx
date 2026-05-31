import { ComingSoon } from "@/components/ComingSoon";

export default function SettingsPage() {
  return (
    <ComingSoon
      title="Settings"
      milestone="M17"
      description="Admin-only configuration: user + role management, threshold knobs (auto-send confidence, cluster threshold, SLA windows), feature flags, and audit-log retention policy."
    />
  );
}
