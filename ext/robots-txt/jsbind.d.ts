// ---- ext/robots-txt: $robotsTxt ----

/**
 * The app's /robots.txt (ext/robots-txt). Rules from every pb_hooks file and extension end up in one file. Anyone can
 * read it: it keeps crawlers out, it doesn't protect anything.
 */
declare const $robotsTxt: {
  /**
   * Adds a line: `disallow` or `allow` a path prefix for `userAgent` (default every crawler, `*`), or an extra
   * `sitemap` URL (absolute, or a path on this app).
   */
  add(rule: { disallow?: string; allow?: string; userAgent?: string; sitemap?: string }): void;
  /**
   * Makes a path prefix private: a Disallow line, left out of the sitemap and llms.txt, and every response under it
   * sent with X-Robots-Tag: noindex.
   */
  private(prefix: string): void;
};
