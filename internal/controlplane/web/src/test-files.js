import { pathToFileURL } from "node:url";

// The src directory as a file URL, which tests resolve the sources they read
// against: new URL("./styles.css", srcDir). A literal new URL(path,
// import.meta.url) would not do, since Vite rewrites it into an asset URL.
export const srcDir = pathToFileURL(`${import.meta.dirname}/`);
