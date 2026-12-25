import { useEffect, useRef, useState } from "react";

// useConfirmButton holds a button that asks through ConfirmInline first. The
// focus returns to the button when the question closes. The question stays open
// when act resolves to false.
export function useConfirmButton(act: () => Promise<unknown>) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const asked = useRef(false);

  useEffect(() => {
    if (!confirming && asked.current) button.current?.focus();
  }, [confirming]);

  async function confirm() {
    setBusy(true);
    try {
      if (await act() !== false) setConfirming(false);
    } finally {
      setBusy(false);
    }
  }

  return {
    confirming,
    button: { ref: button, onClick: () => { asked.current = true; setConfirming(true); } },
    question: { busy, onConfirm: confirm, onCancel: () => setConfirming(false) },
  };
}
