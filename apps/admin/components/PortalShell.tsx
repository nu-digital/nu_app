"use client";

import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import { usePathname, useRouter } from "next/navigation";

import AppHeader from "@/components/AppHeader";
import { fetchMe, logout, type Me } from "@/lib/api";

const MeContext = createContext<Me | null>(null);

/** ログイン中のメンバー。(portal) のレイアウトの内側でだけ使える（未ログインならレイアウトがログイン画面へ送る）。 */
export function useMe(): Me {
  const me = useContext(MeContext);
  if (!me) throw new Error("useMe は PortalShell の内側で使います");
  return me;
}

/**
 * ログイン後の全画面で共有する枠（ヘッダー・ナビ・ログイン状態）。(portal) ルートグループの layout.tsx から1回だけ置く。
 * 機能（物品・記事/作品・会計…）を切り替えても、この枠は再マウントされず、メイン部分だけが切り替わる。
 * ランチャー（/）ではナビを出さない（カードが同じ役割を持つため）。
 */
export default function PortalShell({ children }: { children: ReactNode }) {
  const router = useRouter();
  const pathname = usePathname() ?? "/";
  const [me, setMe] = useState<Me | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    let alive = true;
    fetchMe()
      .then((m) => {
        if (!alive) return;
        if (!m) router.replace("/login");
        else setMe(m);
      })
      .catch(() => alive && router.replace("/login"));
    return () => {
      alive = false;
    };
  }, [router]);

  // 枠そのものは、ログイン確認の前から出す（ヘッダーの位置が変わらないように、中身だけ待つ）
  return (
    <>
      <AppHeader
        displayName={me?.user.displayName ?? ""}
        busy={busy}
        showNav={pathname !== "/"}
        onLogout={async () => {
          setBusy(true);
          try {
            await logout();
          } finally {
            router.replace("/login");
          }
        }}
      />
      {me ? <MeContext.Provider value={me}>{children}</MeContext.Provider> : <main className="page" aria-busy="true" />}
    </>
  );
}
