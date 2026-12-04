// The columns every runner row lines up on, shared by the rows, their head and
// the skeleton, so the loading screen has the shape of the loaded one. On a
// phone a row wraps: name and state, then slots and last contact.
export const columns = {
  row: "flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-2 min-h-(--size-row-touch) sm:min-h-(--size-row-default)",
  state: "order-2 ml-auto shrink-0 sm:order-1 sm:ml-0 sm:w-32",
  // A zero basis keeps the columns on one line however much the runner lists.
  runner: "order-1 min-w-0 flex-1 sm:order-2 sm:basis-0",
  // On a phone, what follows the name and the state starts a line of its own.
  wrap: "order-3 h-0 basis-full sm:hidden",
  slots: "order-4 shrink-0 sm:order-3 sm:w-44",
  contact: "order-5 shrink-0 sm:order-4 sm:w-28",
  actions: "order-6 ml-auto flex shrink-0 justify-end sm:order-5 sm:w-24",
  // The jobs a runner holds sit under its name.
  jobs: "order-last basis-full sm:pl-36",
};
