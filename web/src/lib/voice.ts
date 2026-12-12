// SPDX-License-Identifier: Apache-2.0

export type DictationState =
  | 'idle'
  | 'downloading'
  | 'loading'
  | 'listening'
  | 'transcribing'
  | 'error';

export type DictationModel = 'tiny.en' | 'base.en' | 'small.en';

export interface DictationStatus {
  state: DictationState;
  model: DictationModel;
  models: DictationModel[];
  modelReady: boolean;
  progress: number;
  elapsedMs: number;
  level: number;
  error: string | null;
  permissionGranted: boolean;
}

export interface DictationResultDetail {
  text: string;
  durationMs: number;
  model: string;
}

export interface WorkFortVoiceToggleOptions {
  target?: HTMLElement | null;
  onResult?: (text: string, detail: DictationResultDetail) => void;
}

export interface WorkFortVoiceAPI {
  available(): boolean;
  getStatus(): DictationStatus | null;
  subscribe(cb: (status: DictationStatus) => void): () => void;
  toggle(opts?: WorkFortVoiceToggleOptions): void;
  start?(opts?: WorkFortVoiceToggleOptions): void;
  stop?(): void;
  cancel?(): void;
}

/** Returns Scope's WorkFortVoice bridge if present and available(), else null. */
export function getWorkFortVoice(): WorkFortVoiceAPI | null {
  if (typeof window === 'undefined') return null;
  const api = (window as { WorkFortVoice?: WorkFortVoiceAPI }).WorkFortVoice;
  if (!api || typeof api.available !== 'function' || !api.available()) {
    return null;
  }
  return api;
}

/** Formats elapsed recording duration in m:ss (e.g. 0:04). */
export function formatElapsed(elapsedMs: number): string {
  const totalSec = Math.max(0, Math.floor(elapsedMs / 1000));
  const mins = Math.floor(totalSec / 60);
  const secs = totalSec % 60;
  return `${mins}:${secs.toString().padStart(2, '0')}`;
}
