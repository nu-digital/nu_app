import Badge from "@/components/ui/Badge";
import { expiryState } from "@/lib/assets";

/** 契約期限の札（期限切れ・30日以内を強調。色だけでなく記号と文字でも示す） */
export default function ExpiryBadge({ expiresOn }: { expiresOn: string | null }) {
  const s = expiryState(expiresOn);
  if (s.key === "none") return <span className="user-id">期限なし</span>;
  return <Badge tone={s.tone} icon={s.icon}>{s.label}（{expiresOn}）</Badge>;
}
