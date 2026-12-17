import { createSignal, createUniqueId, Show, type Component } from "solid-js";
import { createDialogFocus } from "../lib/dialogFocus";
import { getCurrencySymbol } from "../subscriptions/format";

const DECIMAL_AMOUNT = /^(?:\d+(?:[.,]\d*)?|[.,]\d+)(?:e[+-]?\d+)?$/i;

interface BalanceEditDialogProps {
  name: string;
  amount: number | null;
  currency: string;
  onClose: () => void;
  onSave: (amount: number) => Promise<void>;
}

export const BalanceEditDialog: Component<BalanceEditDialogProps> = (props) => {
  const id = createUniqueId();
  const [amount, setAmount] = createSignal(props.amount?.toString() ?? "");
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal("");
  let input!: HTMLInputElement;

  const close = () => {
    if (!saving()) props.onClose();
  };
  const focus = createDialogFocus(close);

  const submit = async (event: SubmitEvent) => {
    event.preventDefault();
    if (saving()) return;

    const raw = amount().trim();
    const value = Number(raw.replace(",", "."));
    if (!DECIMAL_AMOUNT.test(raw) || !Number.isFinite(value)) {
      setError("请输入有效的非负余额");
      input.focus();
      return;
    }

    setError("");
    setSaving(true);
    input.focus();
    try {
      await props.onSave(value);
      props.onClose();
    } catch (error) {
      setError(error instanceof Error ? error.message : "保存余额失败，请重试");
    } finally {
      setSaving(false);
    }
  };

  return (
    <div class="dialog-backdrop">
      <div
        class="dialog balance-edit-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby={`${id}-title`}
        aria-describedby={`${id}-subscription`}
        tabindex="-1"
        ref={focus.ref}
        onKeyDown={focus.onKeyDown}
      >
        <h2 id={`${id}-title`}>修改余额</h2>
        <p id={`${id}-subscription`}>{props.name}</p>
        <form class="balance-edit-form" onSubmit={submit}>
          <label>
            当前余额 ({getCurrencySymbol(props.currency)})
            <input
              ref={input}
              type="text"
              inputmode="decimal"
              autocomplete="off"
              value={amount()}
              readOnly={saving()}
              onFocus={(event) => event.currentTarget.select()}
              onInput={(event) => {
                setAmount(event.currentTarget.value);
                setError("");
              }}
            />
          </label>
          <Show when={error()}>
            {(message) => <p role="alert">{message()}</p>}
          </Show>
          <div class="form-actions">
            <button
              type="button"
              class="ghost"
              disabled={saving()}
              onClick={close}
            >
              取消
            </button>
            <button type="submit" disabled={saving()}>
              {saving() ? "保存中…" : "保存"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};
