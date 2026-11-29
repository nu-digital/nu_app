"use client";

import { useState } from "react";

import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import Dialog from "@/components/ui/Dialog";
import Select from "@/components/ui/Select";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { TRANSFER_BASES, basisText, putTransferPolicy, transferPolicyProblem, type TransferBasis } from "@/lib/expense-ops";

/**
 * 予算振替の上限の設定（管理者）。大学の解釈が確定するまでは暫定。変更は監査ログに残る。
 * 保存の前に、現在の設定と新しい設定を並べて確認する。
 */
export default function TransferPolicy({ yearId, pct, basis, onDone }: { yearId: string; pct: number; basis: string; onDone: () => void }) {
  const toast = useToast();
  const current = (TRANSFER_BASES.some((b) => b.value === basis) ? basis : "initial_outflow") as TransferBasis;
  const [p, setP] = useState(String(pct));
  const [b, setB] = useState<TransferBasis>(current);
  const [error, setError] = useState("");
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);

  const changed = p.trim() !== String(pct) || b !== current;
  function ask(e: React.FormEvent) {
    e.preventDefault();
    const m = transferPolicyProblem(p);
    if (m) return setError(m);
    setError("");
    if (changed) setConfirm(true);
  }
  async function save() {
    if (busy) return;
    setBusy(true);
    try {
      await putTransferPolicy(yearId, { pct: Number(p), basis: b });
      setConfirm(false);
      toast("success", "振替の上限を変更しました。");
      onDone();
    } catch (e) {
      setConfirm(false);
      setError(describe(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="transfer-policy" onSubmit={ask} aria-label="振替の上限の設定" noValidate data-testid="transfer-policy">
      <h3>振替の上限の設定</h3>
      <p data-testid="policy-current">現在の設定: <strong>{basisText(current, pct)}</strong></p>
      <p className="hint"><strong>大学の解釈が確定するまでの暫定の設定です。</strong>変更は監査ログに残ります。</p>
      <div className="transfer-grid">
        <Select id="tp-basis" label="上限の基準" value={b} onChange={(v) => setB(v as TransferBasis)}>
          {TRANSFER_BASES.map((x) => <option key={x.value} value={x.value}>{x.label}</option>)}
        </Select>
        <div className="field">
          <label htmlFor="tp-pct">上限（％）</label>
          <input id="tp-pct" className="input" type="number" inputMode="numeric" min={0} max={100} step={1} value={p} onChange={(e) => setP(e.target.value)} />
        </div>
      </div>
      <ul className="hint policy-bases">
        {TRANSFER_BASES.map((x) => <li key={x.value}><strong>{x.label}</strong>: {x.text(Number(p) || 0)}</li>)}
      </ul>
      {error && <Notice kind="error">{error}</Notice>}
      <div className="expense-actions"><Button variant="default" fullWidth={false} type="submit" disabled={busy || !changed}>上限を変更する</Button></div>

      <Dialog open={confirm} title="振替の上限を変更しますか" onClose={() => setConfirm(false)}
        actions={<Button fullWidth={false} disabled={busy} onClick={() => void save()}>変更する</Button>}>
        <dl className="expense-dl" data-testid="policy-confirm">
          <div className="money"><dt>現在の設定</dt><dd>{basisText(current, pct)}</dd></div>
          <div className="money"><dt>新しい設定</dt><dd>{basisText(b, Number(p) || 0)}</dd></div>
        </dl>
        <p className="hint">以降の振替から、この設定で上限を判定します。大学の解釈が確定するまでの暫定で、変更は監査ログに残ります。</p>
      </Dialog>
    </form>
  );
}
