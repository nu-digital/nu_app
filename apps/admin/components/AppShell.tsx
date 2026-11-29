"use client";

import type { ReactNode } from "react";

import { useMe } from "@/components/PortalShell";
import type { Me } from "@/lib/api";

/**
 * 各ページの「ログイン中のメンバーを使う」ための薄い部品。ヘッダー・ログイン確認は (portal)/layout.tsx の PortalShell が1回だけ行う
 * （ここではもう取り直さない。機能の切り替えでヘッダーが再描画されない）。
 */
export default function AppShell({ children }: { children: (me: Me) => ReactNode }) {
  return <>{children(useMe())}</>;
}
