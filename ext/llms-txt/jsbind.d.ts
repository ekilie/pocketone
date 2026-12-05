// ---- ext/llms-txt: $llmsTxt ----

/** llms.txt's types: what a dynamic section's function receives. */
declare namespace llmsTxt {
  /** The request for /llms.txt, for absolute links. */
  interface Request {
    /** scheme://host the request reached the app at, e.g. "https://example.com". */
    origin: string;
    /** Always "/llms.txt". */
    path: string;
  }
}

/**
 * The app's /llms.txt (ext/llms-txt). Sections with the same heading merge under one `## heading`, in the order
 * added. Anyone can read the file: add nothing private.
 */
declare const $llmsTxt: {
  /**
   * Adds a section. content is Markdown, or a function that builds it on each request (it may query $app; return ""
   * to leave the section out). A function that throws leaves its section out and logs the error.
   */
  add(heading: string, content: string | ((req: llmsTxt.Request) => string | Promise<string>)): void;
};
