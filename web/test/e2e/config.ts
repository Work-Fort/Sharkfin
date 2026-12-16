// What setup.ts tells the specs about the daemon it started.
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';

interface Config {
  daemonAddr: string;
  adminToken: string;
  aliceToken: string;
  uploaderTokens: Record<string, string>;
}

export function getConfig(): Config {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}
