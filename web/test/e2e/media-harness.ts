// The real app stores, without the UI, for media-core.spec.ts to drive in a page.
import { initApp, getStores } from '../../src/stores';

Object.assign(window, { sharkfinStores: async () => (await initApp(), getStores()) });
