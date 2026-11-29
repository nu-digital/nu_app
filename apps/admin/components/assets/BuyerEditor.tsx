"use client";

import { useState } from "react";

import MemberPicker from "@/components/MemberPicker";
import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import { PersonChip } from "@/components/ui/Avatar";
import TextField from "@/components/ui/TextField";
import { describe } from "@/lib/api";
import { changeAssetBuyer, changeRequestBuyer, type PersonRef } from "@/lib/assets";

type Picked = { id: string; displayName: string } | null;

/**
 * 購入者・管理担当者の表示と編集（管理者）。購入者は「実際に購入した人」（会計の記録）、管理担当者は「いま面倒を見ている人」で、別々に設定できる。
 * 変更には理由が必要で、変更前後が履歴に残る。アカウントに紐付いていない購入者（台帳の表記）も、あとからメンバーに紐付けられる。
 */
export default function BuyerEditor({ kind, id, buyer, manager, admin, canUnlink, onSaved }: {
  kind: "asset" | "request"; id: string; buyer: PersonRef | null | undefined; manager: PersonRef | null | undefined; admin: boolean; canUnlink: boolean; onSaved: () => Promise<void>;
}) {
  const [open, setOpen] = useState(false);
  const [newBuyer, setNewBuyer] = useState<Picked>(null);
  const [newManager, setNewManager] = useState<Picked>(null);
  const [clearManager, setClearManager] = useState(false);
  const [unlinkName, setUnlinkName] = useState("");
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function save() {
    if (busy) return;
    if (!note.trim()) return setError("変更の理由を入力してください（履歴に残ります）。");
    const body: Parameters<typeof changeAssetBuyer>[1] = { note: note.trim() };
    if (newBuyer) body.buyerUserId = newBuyer.id;
    else if (unlinkName.trim()) { body.buyerUserId = ""; body.buyerName = unlinkName.trim(); }
    if (newManager) body.managerUserId = newManager.id;
    else if (clearManager) body.managerUserId = "";
    if (body.buyerUserId === undefined && body.managerUserId === undefined) return setError("変更する項目を選んでください。");
    setBusy(true);
    setError("");
    try {
      await (kind === "asset" ? changeAssetBuyer(id, body) : changeRequestBuyer(id, body));
      setOpen(false);
      setNewBuyer(null); setNewManager(null); setClearManager(false); setUnlinkName(""); setNote("");
      await onSaved();
    } catch (e) {
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="buyer-block" data-testid="buyer-block">
      <div className="buyer-line">
        {buyer ? <PersonChip name={buyer.displayName} mediaId={buyer.avatarMediaId} linked={buyer.linked} role="実際の購入者" /> : <span className="hint">購入者は未設定です</span>}
      </div>
      <div className="buyer-line">
        {manager ? <PersonChip name={manager.displayName} mediaId={manager.avatarMediaId} role="現在の管理担当者" /> : <span className="hint">管理担当者は未設定（購入者が管理します）</span>}
      </div>
      {admin && !open && <div className="expense-actions"><Button variant="default" fullWidth={false} onClick={() => setOpen(true)}>購入者・管理担当者を変更する</Button></div>}
      {admin && open && (
        <div className="buyer-editor" data-testid="buyer-editor">
          {error && <Notice kind="error">{error}</Notice>}
          <p className="hint">会計の記録に関わるため、変更前後が履歴に残ります。{kind === "asset" ? "購入申請から登録したアセットは、申請の購入者も同じに変わります。" : "紐付いたアセットの購入者も同じに変わります。"}</p>
          <h3>実際の購入者</h3>
          {newBuyer ? <p><PersonChip name={newBuyer.displayName} /> <Button variant="default" fullWidth={false} onClick={() => setNewBuyer(null)}>選び直す</Button></p> : <MemberPicker label="購入者のメンバー" exclude={[]} onPick={(m) => { setNewBuyer({ id: m.id, displayName: m.displayName }); setUnlinkName(""); }} />}
          {canUnlink && !newBuyer && (
            <div className="field"><TextField id={`by-unlink-${id}`} label="アカウントを外して台帳の表記にする（購入者名）" maxLength={100} value={unlinkName} onChange={(v: string) => setUnlinkName(v)} /></div>
          )}
          <h3>現在の管理担当者</h3>
          {newManager ? <p><PersonChip name={newManager.displayName} /> <Button variant="default" fullWidth={false} onClick={() => setNewManager(null)}>選び直す</Button></p> : <MemberPicker label="管理担当者のメンバー" exclude={[]} onPick={(m) => { setNewManager({ id: m.id, displayName: m.displayName }); setClearManager(false); }} />}
          {!newManager && manager && <label className="check"><input type="checkbox" checked={clearManager} onChange={(e) => setClearManager(e.target.checked)} /> 管理担当者を外す</label>}
          <div className="field"><TextField id={`by-note-${id}`} label="変更の理由（必須）" maxLength={300} value={note} onChange={(v: string) => setNote(v)} /></div>
          <div className="expense-actions">
            <Button fullWidth={false} disabled={busy} onClick={() => void save()}>{busy ? "保存しています…" : "変更を保存する"}</Button>
            <Button variant="default" fullWidth={false} disabled={busy} onClick={() => setOpen(false)}>キャンセル</Button>
          </div>
        </div>
      )}
    </div>
  );
}
