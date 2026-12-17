import type { Router } from 'vue-router';

type AddressBar = Pick<Window, 'addEventListener' | 'removeEventListener'> & {
  location: Pick<Location, 'hash'>;
};

// Vue Router listens for address changes only once its first navigation settles,
// and settling rewrites the address, so a change made while the first view loads
// (Back, an edited address) would be lost. Note it and follow it once ready.
export function followEarlyAddressChanges(router: Router, target: AddressBar) {
  let address: string | undefined;
  const note = () => (address = target.location.hash.slice(1) || '/');
  target.addEventListener('popstate', note);
  void router.isReady().then(() => {
    target.removeEventListener('popstate', note);
    if (address !== undefined && address !== router.currentRoute.value.fullPath)
      void router.replace(address);
  });
}
