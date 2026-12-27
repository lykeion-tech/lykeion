import { nextTick, ref, watch, type Ref } from 'vue';

// Keeps a conversation at its latest line as it grows, until the reader
// scrolls up. `content` is what grows inside the scrolling `box`.
export function useFollowLatest(
  box: Ref<HTMLElement | undefined>,
  content: Ref<HTMLElement | undefined>,
  following = true,
) {
  const atBottom = ref(following);
  async function scrollBottom() {
    atBottom.value = true;
    await nextTick();
    if (box.value) box.value.scrollTop = box.value.scrollHeight;
  }
  watch(content, (el, _old, onCleanup) => {
    if (typeof ResizeObserver === 'undefined' || !el) return;
    const observer = new ResizeObserver(() => {
      if (atBottom.value) void scrollBottom();
    });
    observer.observe(el);
    onCleanup(() => observer.disconnect());
  });
  function trackScroll() {
    const el = box.value;
    if (el) atBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
  }
  return { atBottom, scrollBottom, trackScroll };
}
