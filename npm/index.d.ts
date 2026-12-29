export type Severity = 'info' | 'low' | 'medium' | 'high';

export interface Options {
  /** Look for known open-source watermarks in the pixels (PNG, JPEG, GIF). */
  deep?: boolean;
  /** Also remove colour profiles, reviewer names and private-use characters. */
  strict?: boolean;
  /** Turn smart quotes, long dashes and ellipses into ASCII. */
  typography?: boolean;
  /** Data to leave alone. */
  keep?: ('c2pa' | 'icc' | 'orientation' | 'tags')[];
  /** Write a minimal AI disclosure into cleaned images. */
  disclose?: 'ai' | 'composite';
}

export interface Finding {
  rule: string;
  category: string;
  severity: Severity;
  action: 'remove' | 'rewrite' | 'keep' | 'detect';
  where?: string;
  /** Taken from the file: treat it as untrusted. */
  detail?: string;
  tool?: string;
  offset?: number;
  bytes?: number;
  line?: number;
  column?: number;
  count?: number;
}

export interface Report {
  path?: string;
  format: string;
  mime?: string;
  size: number;
  findings: Finding[];
  origin: { ai: 'declared' | 'indicated' | 'none'; tools?: string[]; evidence?: string[] };
  c2pa?: unknown[];
  warnings?: string[];
}

export interface CleanReport extends Report {
  changed: boolean;
  verified: boolean;
  out_size: number;
  residual?: Finding[];
}

export interface Format { name: string; kind: string; [key: string]: unknown }
export interface Rule { id: string; category: string; severity: Severity; action: string; en: string; es: string }

type Data = string | ArrayBuffer | ArrayBufferView;

export function load(wasm?: BufferSource | Response | Promise<BufferSource | Response>): Promise<unknown>;
export function inspect(data: Data, name?: string, options?: Options): Promise<Report>;
export function clean(data: Data, name?: string, options?: Options): Promise<{ data: Uint8Array; report: CleanReport }>;
export function cleanText(text: string, options?: Options): Promise<string>;
export function formats(): Promise<Format[]>;
export function rules(): Promise<Rule[]>;
