import { Loading } from "@/components/ui/States";

/** 画面遷移中にメイン部分へ出す仮表示（ヘッダー・ナビはそのまま）。 */
export default function PortalLoading() {
  return (
    <main className="page" aria-busy="true">
      <Loading />
    </main>
  );
}
