"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import { useCallback, useEffect, useState } from "react";

import AppShell from "@/components/AppShell";
import AssetForm from "@/components/assets/AssetForm";
import { EnrichmentDetail } from "@/components/assets/EnrichmentInfo";
import ExpiryBadge from "@/components/assets/ExpiryBadge";
import { Money, isAdminRole } from "@/components/expense/Common";
import MemberPicker from "@/components/MemberPicker";
import Notice from "@/components/Notice";
import Badge from "@/components/ui/Badge";
import Button from "@/components/ui/Button";
import Select from "@/components/ui/Select";
import { Loading } from "@/components/ui/States";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { assetErrorText, assetKindLabel, getAsset, licenseLabel, putAssetUsers, updateAsset, type Asset, type AssetUser } from "@/lib/assets";
import { getMeta, yen, type Project } from "@/lib/expense";

export default function AssetPage() {
  return <AppShell>{(me) => <Detail admin={isAdminRole(me.user.roles)} />}</AppShell>;
}

const safeHref = (u: string) => (/^https?:\/\//i.test(u) ? u : "");

function Detail({ admin }: { admin: boolean }) {
  const { id } = useParams<{ id: string }>();
  const toast = useToast();
  const [a, setA] = useState<Asset | null>(null);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState(false);
  const reload = useCallback(async () => setA(await getAsset(id)), [id]);
  useEffect(() => {
    let alive = true;
    getAsset(id).then((x) => alive && setA(x)).catch((e) => alive && setError((e as { status?: number }).status === 404 ? "このアセットは見つかりません。" : describe(e)));
    return () => { alive = false; };
  }, [id]);

  if (error) return <main className="page"><Notice kind="error">{error}</Notice><p><Link href="/assets">← アセット一覧へ</Link></p></main>;
  if (!a) return <main className="page"><Loading /></main>;
  const link = safeHref(a.url);
  const users = a.users ?? [];

  return (
    <main className="page wide assets-page">
      <p><Link href="/assets">← アセット一覧へ</Link></p>
      <h1>{a.name}</h1>
      <p className="asset-tags"><Badge tone="neutral" icon={false}>{assetKindLabel(a.kind)}</Badge> <Badge tone={a.licenseType === "unknown" ? "warning" : "info"} icon={a.licenseType === "unknown" ? "?" : false}>ライセンス: {licenseLabel(a.licenseType)}</Badge> <ExpiryBadge expiresOn={a.expiresOn} /></p>

      <section className="panel" aria-labelledby="ad-info">
        <h2 id="ad-info">アセットの情報</h2>
        {editing ? (
          <AssetForm existing={a} onCancel={() => setEditing(false)} onSubmit={async (b) => { await updateAsset(a.id, b); await reload(); setEditing(false); toast("success", "保存しました。"); }} />
        ) : (
          <>
            {a.enrichmentStatus !== undefined && <EnrichmentDetail asset={a} />}
            <dl className="expense-dl">
              <Money label="利用可能人数" value={a.seats ? `${a.seats}人` : "未設定"} note={`使用中 ${a.userCount}人`} />
              <Money label="購入元" value={a.vendor || "—"} />
              {a.url && <div className="money"><dt>URL</dt><dd className="user-id">{link ? <a href={link} target="_blank" rel="noopener noreferrer">{a.url}</a> : a.url}</dd></div>}
              <Money label="金額" value={a.priceYen != null ? yen(a.priceYen) : "—"} />
              <Money label="購入日" value={a.purchasedOn ?? "—"} note={a.purchaser ? `購入者 ${a.purchaser}さん` : undefined} />
              <Money label="契約期限" value={a.expiresOn ?? "期限なし"} note={a.autoRenew == null ? undefined : a.autoRenew ? "自動更新あり" : "自動更新なし"} />
              {a.note && <div className="money"><dt>備考</dt><dd className="pre">{a.note}</dd></div>}
              {a.requestId && <div className="money"><dt>関連する申請</dt><dd><Link href={`/expense/requests/${a.requestId}`}>購入申請を開く</Link></dd></div>}
            </dl>
            <p className="hint">ライセンスキー・パスワードは保存していません。アセットのファイル自体の配布でもありません。</p>
            {admin && <div className="expense-actions"><Button variant="default" fullWidth={false} onClick={() => setEditing(true)}>情報を編集する</Button></div>}
          </>
        )}
      </section>

      <section className="panel" aria-labelledby="ad-users">
        <h2 id="ad-users">利用者と、使っている作品・イベント（{users.length}人{a.seats ? ` / ${a.seats}人まで` : ""}）</h2>
        {users.length === 0 ? <p className="hint">まだ登録されていません。</p> : (
          <ul className="items" data-testid="asset-users">
            {users.map((u) => (
              <li key={u.userId} className="item"><div className="grow"><p className="expense-title">{u.displayName}さん</p><p className="user-id">{u.projectName ? `使っている作品・イベント: ${u.projectName}` : "作品・イベントの指定なし"}</p></div></li>
            ))}
          </ul>
        )}
        {admin && <UsersEditor key={`${a.id}-${users.map((u) => u.userId + u.projectId).join()}`} asset={a} onSaved={async () => { await reload(); toast("success", "利用者を保存しました。"); }} />}
      </section>
    </main>
  );
}

/** 利用者と制作の設定（管理者）。利用可能人数を超えるとAPIが422 SEATS_EXCEEDEDで拒否する。 */
function UsersEditor({ asset, onSaved }: { asset: Asset; onSaved: () => Promise<void> }) {
  const [rows, setRows] = useState<AssetUser[]>(asset.users ?? []);
  const [projects, setProjects] = useState<Project[]>([]);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let alive = true;
    getMeta().then((m) => alive && setProjects(m.projects)).catch(() => undefined);
    return () => { alive = false; };
  }, []);
  const over = asset.seats != null && rows.length > asset.seats;

  async function save() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await putAssetUsers(asset.id, rows.map((r) => ({ userId: r.userId, projectId: r.projectId })));
      await onSaved();
    } catch (e) {
      setError(assetErrorText(e) ?? describe(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="asset-users-editor" data-testid="users-editor">
      <h3>利用者と制作を設定する</h3>
      <p className="hint">使う人と、その人がこのアセットを使っている作品・イベントを選びます。</p>
      {error && <Notice kind="error">{error}</Notice>}
      {over && <p className="hint" data-testid="seats-over"><Badge tone="warning" icon="!">人数が多すぎます</Badge> 利用可能人数（{asset.seats}人）を超えています。保存はできません。</p>}
      <ul className="items">
        {rows.map((r, i) => (
          <li key={r.userId} className="item asset-user-row">
            <div className="grow">
              <p className="expense-title">{r.displayName}さん</p>
              <Select id={`au-p-${i}`} label="使っている作品・イベント" value={r.projectId} onChange={(v) => setRows((c) => c.map((x, j) => (j === i ? { ...x, projectId: v, projectName: projects.find((p) => p.id === v)?.name ?? "" } : x)))}>
                <option value="">指定しない</option>
                {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
              </Select>
            </div>
            <Button variant="default" fullWidth={false} onClick={() => setRows((c) => c.filter((_, j) => j !== i))}>外す</Button>
          </li>
        ))}
      </ul>
      <MemberPicker label="利用者を追加" exclude={rows.map((r) => r.userId)} onPick={(m) => setRows((c) => [...c, { userId: m.id, displayName: m.displayName, projectId: "", projectName: "" }])} />
      <div className="expense-actions"><Button fullWidth={false} disabled={busy} onClick={() => void save()}>{busy ? "保存しています…" : "利用者を保存する"}</Button></div>
    </div>
  );
}
