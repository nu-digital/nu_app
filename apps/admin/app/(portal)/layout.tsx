import PortalShell from "@/components/PortalShell";

/** ログイン後の全画面の共通レイアウト。ヘッダーとナビはここで1回だけ描画され、画面遷移で維持される。 */
export default function PortalLayout({ children }: { children: React.ReactNode }) {
  return <PortalShell>{children}</PortalShell>;
}
