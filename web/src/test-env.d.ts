// React reads this flag from the global scope to know that act() wraps the
// updates a test makes.
declare global {
  var IS_REACT_ACT_ENVIRONMENT: boolean | undefined;
}

export {};
