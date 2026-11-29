"use client";

import { useState } from "react";

import Notice from "@/components/Notice";
import Button from "@/components/ui/Button";
import Checkbox from "@/components/ui/Checkbox";
import Dialog from "@/components/ui/Dialog";
import Select from "@/components/ui/Select";
import Textarea from "@/components/ui/Textarea";
import { useToast } from "@/components/ui/Toast";
import { describe } from "@/lib/api";
import { basisText } from "@/lib/expense-ops";
import { createTransfer, isTransferLimit, transferErrorText, transferProblem, yen, type CategoryBudget } from "@/lib/expense";

/**
 * 予算振替のフォーム（管理者）。カテゴリ間で予算枠を移す。履歴に残り、削除できない。
 * 上限（当初予算の30%・暫定）を超えると API が 422 TRANSFER_LIMIT を返す。内訳を見せ、確認のチェックを入れたときだけ再送する。
 */
export default function TransferForm({ yearId, categories, targets, limitPct, basis, onDone }: { yearId: string; categories: CategoryBudget[]; targets: { id: string; name: string }[]; limitPct: number; basis?: string; onDone: () => void }) {
  const toast = useToast();
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [amount, setAmount] = useState("");
  const [reason, setReason] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [over, setOver] = useState<{ detail: string; checked: boolean } | null>(null);

  // 振替元は予算枠のあるカテゴリ（予算外の行は除く）。振替先は、まだ予算枠のないカテゴリも選べる
  const options = categories.filter((c) => c.id !== "" && (c.budgetYen > 0 || c.initialYen > 0));
  const src = options.find((c) => c.id === from);

  async function send(confirmOverLimit: boolean) {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await createTransfer(yearId, { fromCategoryId: from, toCategoryId: to, amountYen: Number(amount), reason: reason.trim(), ...(confirmOverLimit ? { confirmOverLimit: true } : {}) });
      setOver(null);
      toast("success", `${yen(Number(amount))}を振り替えました。`);
      setAmount("");
      setReason("");
      onDone();
    } catch (e) {
      if (isTransferLimit(e) && !confirmOverLimit) setOver({ detail: describe(e), checked: false });
      else {
        setOver(null);
        setError(transferErrorText(e) ?? describe(e));
      }
    } finally {
      setBusy(false);
    }
  }

  function submit(e: React.FormEvent) {
    e.preventDefault();
    const p = transferProblem({ fromCategoryId: from, toCategoryId: to, amount, reason });
    if (p) return setError(p);
    void send(false);
  }

  return (
    <form onSubmit={submit} className="transfer-form" aria-label="予算の振替" noValidate>
      <div className="transfer-grid">
        <Select id="tf-from" label="振替元（予算を減らす）" value={from} onChange={setFrom}>
          <option value="">選んでください</option>
          {options.map((c) => <option key={c.id} value={c.id}>{c.name}（予算枠 {yen(c.budgetYen)}）</option>)}
        </Select>
        <Select id="tf-to" label="振替先（予算を増やす）" value={to} onChange={setTo}>
          <option value="">選んでください</option>
          {targets.filter((c) => c.id !== from).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
        </Select>
        <div className="field">
          <label htmlFor="tf-amount">金額（円）</label>
          <input id="tf-amount" className="input" type="number" inputMode="numeric" min={1} step={1} value={amount} onChange={(e) => setAmount(e.target.value)} />
          {src && <p className="hint">振替元の現在の予算枠は {yen(src.budgetYen)}、当初予算は {yen(src.initialYen)} です。</p>}
        </div>
      </div>
      <Textarea id="tf-reason" label="理由（履歴に残ります）" rows={2} maxLength={500} value={reason} onChange={setReason} />
      {error && <Notice kind="error">{error}</Notice>}
      <div className="expense-actions"><Button fullWidth={false} type="submit" disabled={busy}>予算を振り替える</Button></div>
      <p className="hint" data-testid="transfer-note">振替の上限: {basisText(basis, limitPct)}。<strong>この上限は暫定の解釈です。制度上の確認が必要です。</strong>振替は取り消せず、すべて履歴に残ります。</p>

      <Dialog open={over !== null} title="上限を超える振替です" onClose={() => setOver(null)}
        actions={<Button variant="danger" fullWidth={false} disabled={busy || !over?.checked} onClick={() => void send(true)}>上限を超えて振り替える</Button>}>
        {over && (
          <div>
            <p className="pre" data-testid="transfer-limit-detail">{over.detail}</p>
            <p className="hint">上限は暫定の解釈です。団体の制度上、問題がないと確認できた場合だけ実行してください。確認したことは履歴に残ります。</p>
            <Checkbox id="tf-confirm" label="制度上問題ないことを確認した" checked={over.checked} onChange={(c) => setOver({ ...over, checked: c })} />
          </div>
        )}
      </Dialog>
    </form>
  );
}
