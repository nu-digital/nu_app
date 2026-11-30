import TokenPasswordForm from "@/components/TokenPasswordForm";

export const metadata = { title: "パスワードの設定 | nu_app", referrer: "no-referrer" as const };

export default function InvitePage() {
  return (
    <TokenPasswordForm
      kind="accept-invite"
      title="パスワードを設定する"
      lead="nu_digital ポータルへの初回登録です。"
      done="パスワードを設定しました。ポータルにログインできます。"
    />
  );
}
