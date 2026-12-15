/** テキストをコピーする。ブラウザが拒否した場合(非セキュアコンテキスト、権限拒否)は false を返す。 */
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}
