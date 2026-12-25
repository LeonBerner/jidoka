import { RunnerService, type Runner } from "@/gen/jidoka/v1/runners_pb";
import { useAction, useWrite } from "@/api/query";
import { useConfirmButton } from "@/components/use-confirm-button";

export function useRemoval(runner: Runner) {
  const { error, run, clearError } = useAction();
  const removeRunner = useWrite(RunnerService.method.removeRunner);
  const { confirming, button, question } = useConfirmButton(() => run("remove", () => removeRunner.mutateAsync({ name: runner.name })));
  return {
    confirming,
    button,
    question: { ...question, onCancel: () => { clearError(); question.onCancel(); } },
    error,
  };
}
