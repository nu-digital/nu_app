/** 取り込み時に追加された定型注記を除き、利用者が書いた説明を表示する。保存値は保持する。 */
export function displayNote(value: string): string {
  return value
    .replaceAll("（会計台帳から移行。保管場所・貸出状況は未確認）", "")
    .replaceAll("（会計台帳から移行。ライセンス形態・契約期限は未確認のものがあります）", "")
    .trim();
}
