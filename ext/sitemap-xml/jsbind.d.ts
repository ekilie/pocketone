// ---- ext/sitemap-xml: $sitemapXml ----

/** sitemap.xml's types. */
declare namespace sitemapXml {
  /** A URL: a path on this app ("/blog/hello") or a full URL, with when it last changed if you know. */
  type Entry = string | { path: string; lastmod?: string | Date };
  /** What a source function receives. */
  interface Request {
    /** scheme://host the request reached the app at, e.g. "https://example.com". */
    origin: string;
  }
}

/**
 * The app's /sitemap.xml (ext/sitemap-xml). Private paths (robots.txt) are left out of whatever you add.
 */
declare const $sitemapXml: {
  /**
   * Adds URLs: an entry, an array of entries, or a function returning them, run when the sitemap is built (it may
   * query $app). A function that throws is left out and logged.
   */
  add(entries: sitemapXml.Entry | sitemapXml.Entry[] | ((req: sitemapXml.Request) => sitemapXml.Entry[] | Promise<sitemapXml.Entry[]>)): void;
};
