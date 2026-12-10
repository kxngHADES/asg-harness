"use strict";
// Lossless JSON: JSON.parse turns 12345678901234567890 into
// 12345678901234567000 and 0.10 into 0.1. Tables and data views must show
// values exactly, so they parse with this instead: numbers become JNum
// objects that keep their source text.
(function (root, factory) {
  const api = factory();
  if (typeof module === "object" && module.exports) module.exports = api;
  else root.ASGJson = api;
})(typeof globalThis !== "undefined" ? globalThis : this, function () {
  class JNum {
    constructor(raw) { this.raw = raw; }
    valueOf() { return Number(this.raw); }
    toString() { return this.raw; }
  }

  const MAX_DEPTH = 500;

  function parse(text) {
    const s = String(text);
    let i = 0;
    const fail = (m) => { throw new SyntaxError(`${m} at position ${i}`); };
    const ws = () => { while (i < s.length && " \t\n\r".includes(s[i])) i++; };
    const value = (depth) => {
      if (depth > MAX_DEPTH) fail("nested too deeply");
      ws();
      const c = s[i];
      if (c === "{") {
        i++; ws();
        const o = Object.create(null);
        const keys = [];
        if (s[i] === "}") { i++; return { __obj: o, keys }; }
        for (;;) {
          ws();
          if (s[i] !== '"') fail("expected a key");
          const k = str();
          ws();
          if (s[i++] !== ":") fail("expected ':'");
          if (!(k in o)) keys.push(k);
          o[k] = value(depth + 1);
          ws();
          if (s[i] === ",") { i++; continue; }
          if (s[i] === "}") { i++; return { __obj: o, keys }; }
          fail("expected ',' or '}'");
        }
      }
      if (c === "[") {
        i++; ws();
        const a = [];
        if (s[i] === "]") { i++; return a; }
        for (;;) {
          a.push(value(depth + 1));
          ws();
          if (s[i] === ",") { i++; continue; }
          if (s[i] === "]") { i++; return a; }
          fail("expected ',' or ']'");
        }
      }
      if (c === '"') return str();
      if (s.startsWith("true", i)) { i += 4; return true; }
      if (s.startsWith("false", i)) { i += 5; return false; }
      if (s.startsWith("null", i)) { i += 4; return null; }
      const m = /^-?(0|[1-9]\d*)(\.\d+)?([eE][+-]?\d+)?/.exec(s.slice(i, i + 400));
      if (m && m[0]) { i += m[0].length; return new JNum(m[0]); }
      fail("unexpected character");
    };
    const str = () => {
      const start = i;
      i++;
      for (; i < s.length; i++) {
        if (s[i] === "\\") { i++; continue; }
        if (s[i] === '"') { i++; return JSON.parse(s.slice(start, i)); }
      }
      fail("unterminated string");
    };
    const v = value(0);
    ws();
    if (i < s.length) fail("unexpected trailing text");
    return v;
  }

  const isObj = (v) => v !== null && typeof v === "object" && v.__obj !== undefined;
  const get = (v, k) => (isObj(v) ? v.__obj[k] : undefined);
  const keys = (v) => (isObj(v) ? v.keys : []);

  // text shows a parsed value exactly as written (strings unquoted).
  function text(v) {
    if (v === null) return "null";
    if (v instanceof JNum) return v.raw;
    if (typeof v === "string") return v;
    if (typeof v === "boolean") return String(v);
    return stringify(v);
  }

  // stringify writes a parsed value back as compact JSON, numbers unchanged.
  function stringify(v) {
    if (v === null) return "null";
    if (v instanceof JNum) return v.raw;
    if (typeof v === "string") return JSON.stringify(v);
    if (typeof v === "boolean") return String(v);
    if (Array.isArray(v)) return "[" + v.map(stringify).join(",") + "]";
    if (isObj(v)) return "{" + v.keys.map((k) => JSON.stringify(k) + ":" + stringify(v.__obj[k])).join(",") + "}";
    return "null";
  }

  return { parse, JNum, isObj, get, keys, text, stringify };
});
