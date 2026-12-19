import { useState, type ChangeEvent, type FormEvent, type KeyboardEvent } from "react";
import { CalendarClock, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/ui/error-banner";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { TextLink } from "@/components/ui/text-link";
import { AutomationService } from "@/gen/jidoka/v1/automations_pb";
import { automationSpec } from "../automations";
import { useSubmit } from "../automations/use-automation-form";
import { EffortSelect } from "../agent-option-fields";
import { harnessOptionLabel, supportedHarnesses } from "../new-job";
import { PipelineInputs } from "../new-job/pipeline-inputs";
import { useJobDraft } from "../new-job/use-job-draft";
import { useRunOptions, type RunOptions } from "../new-job/use-run-options";
import { noBudget } from "../budget";
import { useWrite } from "../query";
import { isApplePlatform } from "../shortcuts";
import { automationName } from "./home";

const promptId = "home-prompt";

// A start that cannot go ahead focuses the first control with an error.
const fieldID = (key: string) => key === "prompt" ? promptId : `new-job-input-${key.slice("input:".length)}`;

const isSubmitShortcut = (event: KeyboardEvent) => event.key === "Enter" && (event.metaKey || event.ctrlKey);

// ComposerForm starts a job through the same draft as New job. Save as
// automation keeps the same fields, to run again by hand or on a schedule set
// later.
function ComposerForm({ options }: { options: RunOptions }) {
  const draft = useJobDraft(options);
  const { repo, pipeline, harness, model, effort, advisor, prompt, inputs, declaredInputs, onlineHarnesses, errors, pending } = draft;
  const [naming, setNaming] = useState(false);
  const [name, setName] = useState("");
  const [saved, setSaved] = useState("");
  const save = useSubmit();
  const createAutomation = useWrite(AutomationService.method.createAutomation);
  const apple = isApplePlatform();

  async function start(event: FormEvent | KeyboardEvent) {
    event.preventDefault();
    const fix = await draft.start();
    if (fix) document.getElementById(fieldID(fix))?.focus();
  }

  function startOnShortcut(event: KeyboardEvent) {
    if (isSubmitShortcut(event)) start(event);
  }

  function openSave() {
    const fix = draft.check();
    if (fix) {
      document.getElementById(fieldID(fix))?.focus();
      return;
    }
    setName(automationName(prompt));
    setSaved("");
    setNaming(true);
  }

  function saveAutomation() {
    const chosen = name.trim();
    if (!chosen || save.pending) return;
    const spec = automationSpec({ name: chosen, repository: repo, baseBranch: "", pipeline, harness, model, effort, advisor, schedule: "", timezone: "", inputs, prompt, budget: noBudget, dailyBudget: noBudget }, { pipelineInputs: declaredInputs });
    save.submit(() => createAutomation.mutateAsync({ name: chosen, spec }), () => {
      setSaved(chosen);
      setNaming(false);
    });
  }

  function nameKeys(event: KeyboardEvent<HTMLInputElement>) {
    event.stopPropagation();
    if (event.key === "Enter") {
      event.preventDefault();
      saveAutomation();
    }
    if (event.key === "Escape") setNaming(false);
  }

  return <div className="flex min-w-0 flex-col gap-3">
    <form data-composer onSubmit={start} onKeyDown={startOnShortcut} noValidate aria-label="Start a job" className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-col gap-1">
        <label htmlFor={promptId} className="sr-only">What should Jidoka do?</label>
        <Textarea
          id={promptId}
          rows={2}
          value={prompt}
          onChange={(event: ChangeEvent<HTMLTextAreaElement>) => draft.setPrompt(event.target.value)}
          placeholder="What should Jidoka do? Describe the change, or paste a spec."
          aria-invalid={errors.prompt ? true : undefined}
          aria-describedby={errors.prompt ? `${promptId}-error` : undefined}
          disabled={pending}
          className="max-h-96 min-h-20 resize-none rounded-container px-4 py-3 text-md field-sizing-content"
        />
        {errors.prompt && <p id={`${promptId}-error`} role="alert" className="text-xs text-(--status-stopped-fg)">{errors.prompt}</p>}
      </div>
      {declaredInputs.length > 0 && <PipelineInputs declared={declaredInputs} values={inputs} errors={errors} disabled={pending} onChange={draft.setInput} onKeyDown={startOnShortcut} />}
      <div className="flex flex-wrap items-center gap-2">
        <Select aria-label="Repository" value={repo} onChange={(event: ChangeEvent<HTMLSelectElement>) => draft.setRepo(event.target.value)} disabled={pending} className="w-auto max-w-full">
          {options.repositories.map(item => <option key={item} value={item}>{item}</option>)}
        </Select>
        <Select aria-label="Pipeline" value={pipeline} onChange={(event: ChangeEvent<HTMLSelectElement>) => draft.changePipeline(event.target.value)} disabled={pending} className="w-auto max-w-full">
          {options.pipelines.map(item => <option key={item.name} value={item.name}>{item.name}</option>)}
        </Select>
        <Select aria-label="Harness" value={harness} onChange={(event: ChangeEvent<HTMLSelectElement>) => draft.changeHarness(event.target.value)} disabled={pending} className="w-auto max-w-full">
          <option value="">Pipeline’s agents</option>
          {supportedHarnesses.map(item => <option key={item} value={item}>{harnessOptionLabel(item, onlineHarnesses)}</option>)}
        </Select>
        <Input aria-label="Model" value={model} onChange={(event: ChangeEvent<HTMLInputElement>) => draft.setModel(event.target.value)} placeholder="Default model" autoComplete="off" spellCheck={false} disabled={pending} className="w-40" />
        <EffortSelect aria-label="Effort" harness={harness} value={effort} onValue={draft.setEffort} unset="Default effort" disabled={pending} className="w-auto max-w-full" />
        <span className="flex flex-1 flex-wrap items-center justify-end gap-2">
          <Button variant="ghost" onClick={openSave} disabled={pending || save.pending} aria-expanded={naming}>
            <CalendarClock aria-hidden="true" />
            Save as automation
          </Button>
          <Button type="submit" variant="primary" disabled={pending} aria-busy={pending || undefined} aria-keyshortcuts="Meta+Enter Control+Enter">
            {pending && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
            {pending ? "Starting" : "Start job"}
            {!pending && <span aria-hidden="true" className="rounded-inner border border-current/40 px-1 text-xs font-normal max-md:hidden">{apple ? "⌘↵" : "Ctrl ↵"}</span>}
          </Button>
        </span>
      </div>
      {naming && <div data-composer-automation className="flex flex-wrap items-center gap-2">
        <label htmlFor="home-automation-name" className="text-sm text-text-secondary">Automation name</label>
        <Input id="home-automation-name" value={name} onChange={(event: ChangeEvent<HTMLInputElement>) => setName(event.target.value)} onKeyDown={nameKeys} autoComplete="off" spellCheck={false} disabled={save.pending} autoFocus className="w-64 max-w-full" />
        <Button onClick={saveAutomation} disabled={save.pending || !name.trim()} aria-busy={save.pending || undefined}>
          {save.pending && <LoaderCircle className="motion-safe:animate-spin-running" aria-hidden="true" />}
          {save.pending ? "Saving" : "Save automation"}
        </Button>
        <Button variant="ghost" onClick={() => setNaming(false)} disabled={save.pending}>Cancel</Button>
      </div>}
    </form>
    {draft.error && <ErrorBanner message={draft.error} />}
    {naming && save.error && <ErrorBanner message={save.error} />}
    {saved && <p role="status" className="text-sm text-text-secondary">
      Saved as automation <span className="font-mono text-text-primary">{saved}</span>. Run it, or give it a schedule, in <TextLink href="#/automations">Automations</TextLink>.
    </p>}
  </div>;
}

export function Composer({ isAdmin }: { isAdmin: boolean }) {
  const { options, loadError, retrying, retry } = useRunOptions();
  if (!options && loadError) return <ErrorBanner message={loadError} onRetry={retry} retrying={retrying} />;
  if (!options) return <div aria-busy="true">
    <span className="sr-only">Loading the composer</span>
    <Skeleton shape="block" className="h-32 rounded-container" />
  </div>;
  if (!options.repositories.length) {
    return <p className="text-sm text-text-secondary">
      A job works on a repository, and none is connected yet. {isAdmin ? <TextLink href="#/settings/projects">Connect one in Projects</TextLink> : "Ask an admin to connect one in Projects."}
    </p>;
  }
  return <ComposerForm options={options} />;
}
