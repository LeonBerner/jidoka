// SignedOutError says the control plane no longer knows the caller, so the app
// shows the sign-in screen. It is plain JavaScript so the modules that unit
// tests load straight into Node, without Vite, can import it.
export class SignedOutError extends Error {
  constructor() { super("Sign in to continue."); this.name = "SignedOutError"; }
}
