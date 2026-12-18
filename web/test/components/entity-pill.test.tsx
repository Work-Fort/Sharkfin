// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flush } from 'solid-js';
import { render } from '@solidjs/web';
import { Message } from '../../src/components/message';
import { InlineNodes } from '../../src/components/markdown-content';
import { parseInlines } from '../../src/lib/markdown';
import type { ResolvedEntity } from '../../src/lib/entities';
import { resetEntityCache } from '../../src/stores/entities';

const WI = 'wi_04063536';
const DOC = 'doc_5022e24a7566f03c';
const MISSING = 'wi_deadbeef';

const ENTITIES: Record<string, ResolvedEntity> = {
  [WI]: {
    id: WI,
    kind: 'work_item',
    title: 'feat(web): clickable entity pills via the Scope host bridge',
    route: `/forts/kaz/flow/work-items/${WI}?project_id=prj_1`,
    status: 'In progress',
    subtitle: 'sharkfin-sdlc',
    tone: 'success',
  },
  [DOC]: { id: DOC, kind: 'memory_doc', title: 'Naming convention', route: `/forts/kaz/hive/docs/${DOC}` },
};

function installBridge() {
  const bridge = {
    resolve: vi.fn(async (ids: string[]) => Object.fromEntries(ids.filter((id) => ENTITIES[id]).map((id) => [id, ENTITIES[id]!]))),
    navigate: vi.fn(),
  };
  window.__WORKFORT_ENTITIES__ = bridge;
  return bridge;
}

function renderMessage(body: string) {
  const el = document.createElement('div');
  document.body.append(el);
  render(() => <Message from="alice" body={body} sentAt="2026-12-18T04:00:00Z" />, el);
  return el;
}

async function resolved() {
  await new Promise((r) => setTimeout(r, 60));
  flush();
}

describe('entity pills', () => {
  beforeEach(() => resetEntityCache());
  afterEach(() => {
    delete window.__WORKFORT_ENTITIES__;
    resetEntityCache();
    document.body.innerHTML = '';
  });

  it('renders bare prose and single-token inline code IDs as linked pills once resolved', async () => {
    const bridge = installBridge();
    const el = renderMessage(`Shipped ${WI}, see \`${DOC}\`.`);
    // Raw IDs while pending.
    expect(el.querySelector('.sf-entity-pill')).toBeNull();
    expect(el.querySelector('.sf-msg__text')!.textContent).toBe(`Shipped ${WI}, see ${DOC}.`);
    expect(el.querySelector('.sf-msg__text code')!.textContent).toBe(DOC);

    await resolved();
    expect(bridge.resolve).toHaveBeenCalledTimes(1);
    expect(bridge.resolve.mock.calls[0]![0]).toEqual([WI, DOC]);
    const pills = [...el.querySelectorAll<HTMLAnchorElement>('a.sf-entity-pill')];
    expect(pills.map((a) => a.getAttribute('href'))).toEqual([ENTITIES[WI]!.route, ENTITIES[DOC]!.route]);
    expect(pills[0]!.querySelector('.sf-entity-pill__title')!.textContent).toBe(ENTITIES[WI]!.title);
    expect(pills[0]!.classList.contains('sf-entity-pill--success')).toBe(true);
    expect(pills[1]!.classList.contains('sf-entity-pill--neutral')).toBe(true);
    expect(el.querySelector('.sf-msg__text code')).toBeNull();
    // Trailing punctuation stays outside.
    expect(el.querySelector('.sf-msg__text p')!.lastChild!.textContent).toBe('.');
  });

  it('shows the full title, raw ID, status and subtitle in a tooltip', async () => {
    installBridge();
    const el = renderMessage(`Shipped ${WI}`);
    await resolved();
    const tooltip = el.querySelector('void-tooltip.sf-entity-tooltip')!;
    expect(tooltip.querySelector('void-tooltip-trigger a.sf-entity-pill')).toBeTruthy();
    const content = tooltip.querySelector('void-tooltip-content')!;
    expect(content.querySelector('.sf-entity-tooltip__title')!.textContent).toBe(ENTITIES[WI]!.title);
    expect(content.querySelector('.sf-entity-tooltip__id')!.textContent).toBe(WI);
    expect(content.querySelector('.sf-entity-tooltip__meta')!.textContent).toBe('In progress · sharkfin-sdlc');
  });

  it('navigates through the bridge on a primary click only', async () => {
    const bridge = installBridge();
    const el = renderMessage(`Shipped ${WI}`);
    await resolved();
    const pill = el.querySelector<HTMLAnchorElement>('a.sf-entity-pill')!;

    const plain = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0 });
    pill.dispatchEvent(plain);
    expect(plain.defaultPrevented).toBe(true);
    expect(bridge.navigate).toHaveBeenCalledWith(ENTITIES[WI]!.route);

    for (const init of [{ metaKey: true }, { ctrlKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }]) {
      const e = new MouseEvent('click', { bubbles: true, cancelable: true, button: 0, ...init });
      // Keep jsdom from following the link.
      el.addEventListener('click', (ev) => ev.preventDefault(), { once: true });
      pill.dispatchEvent(e);
    }
    expect(bridge.navigate).toHaveBeenCalledTimes(1);
  });

  it('keeps raw IDs for omitted (403/404) IDs', async () => {
    installBridge();
    const el = renderMessage(`${MISSING} and \`${MISSING}\``);
    await resolved();
    expect(el.querySelector('.sf-entity-pill')).toBeNull();
    expect(el.querySelector('.sf-msg__text')!.textContent).toBe(`${MISSING} and ${MISSING}`);
    expect(el.querySelector('.sf-msg__text code')!.textContent).toBe(MISSING);
  });

  it('leaves multi-token code, fenced code, links and URLs untouched', async () => {
    const bridge = installBridge();
    const el = renderMessage(
      [
        `\`flow items get ${WI}\` [${WI}](https://example.test/x) https://example.test/${WI}`,
        '',
        '```',
        WI,
        '```',
      ].join('\n'),
    );
    await resolved();
    expect(bridge.resolve).not.toHaveBeenCalled();
    expect(el.querySelector('.sf-entity-pill')).toBeNull();
    expect(el.querySelector('.sf-msg__text p code')!.textContent).toBe(`flow items get ${WI}`);
    expect(el.querySelector('a a')).toBeNull();
    expect(el.querySelectorAll('.sf-msg__text a').length).toBe(2);
  });

  it('makes no requests and renders raw IDs in standalone mode', async () => {
    const el = renderMessage(`Shipped ${WI} \`${DOC}\``);
    await resolved();
    expect(el.querySelector('.sf-entity-pill')).toBeNull();
    expect(el.querySelector('.sf-msg__text')!.textContent).toBe(`Shipped ${WI} ${DOC}`);
    expect(el.querySelector('.sf-msg__text code')!.textContent).toBe(DOC);
  });

  it('never draws code pills inside an inert control or a link', () => {
    const renderCode = vi.fn((code: string) => <b>{code}</b>);
    const renderText = vi.fn((text: string) => <>{text}</>);
    const el = document.createElement('div');
    render(
      () => (
        <>
          <InlineNodes nodes={parseInlines(`\`${WI}\``)} renderCode={renderCode} inert />
          <InlineNodes nodes={parseInlines(`[\`${WI}\` ${DOC}](https://example.test)`)} renderCode={renderCode} renderText={renderText} />
        </>
      ),
      el,
    );
    expect(renderCode).not.toHaveBeenCalled();
    expect(el.querySelectorAll('code').length).toBe(2);
    expect(renderText).toHaveBeenCalledWith(` ${DOC}`, { inLink: true });
  });
});
