import { nextTick, onMounted, onUnmounted, ref } from 'vue';

/** A button's menu: arrow keys, Home, End and Escape, and closing when attention leaves it. */
export function useMenu() {
  const open = ref(false),
    anchor = ref<HTMLElement>(),
    trigger = ref<HTMLButtonElement>();
  const items = () => [
    ...(anchor.value?.querySelectorAll<HTMLButtonElement>('[role^="menuitem"]') ?? []),
  ];
  function close(restoreFocus = false) {
    open.value = false;
    if (restoreFocus) trigger.value?.focus();
  }
  async function show(position: 'checked' | 'first' | 'last' = 'checked') {
    open.value = true;
    await nextTick();
    const all = items();
    const checked = all.find((item) => item.getAttribute('aria-checked') === 'true');
    (position === 'last' ? all.at(-1) : (position === 'checked' && checked) || all[0])?.focus();
  }
  function keys(event: KeyboardEvent) {
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      close(true);
      return;
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const all = items();
    if (!all.length) return;
    event.preventDefault();
    const index = all.indexOf(document.activeElement as HTMLButtonElement);
    const next =
      event.key === 'Home'
        ? 0
        : event.key === 'End'
          ? all.length - 1
          : index < 0
            ? event.key === 'ArrowDown'
              ? 0
              : all.length - 1
            : (index + (event.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length;
    all[next]?.focus();
  }
  const outside = (target: EventTarget | null) => !anchor.value?.contains(target as Node | null);
  function leave(event: FocusEvent) {
    if (outside(event.relatedTarget)) close();
  }
  const press = (event: PointerEvent) => {
    if (outside(event.target)) close();
  };
  onMounted(() => document.addEventListener('pointerdown', press));
  onUnmounted(() => document.removeEventListener('pointerdown', press));
  return { open, anchor, trigger, close, show, keys, leave };
}
