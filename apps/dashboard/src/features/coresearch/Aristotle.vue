<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue';
import type { AnimationItem } from 'lottie-web';
// still: the first frame only; the animated mascot belongs to the chat assistant.
const props = withDefaults(defineProps<{ portrait?: boolean; still?: boolean }>(), {
  portrait: true,
  still: false,
});
const host = ref<HTMLElement>();
let animation: AnimationItem | undefined;
let unmounted = false;
// The player loads with the first mascot, not with the app.
onMounted(async () => {
  const { default: lottie } = await import('lottie-web/build/player/lottie_light');
  if (unmounted || !host.value) return;
  animation = lottie.loadAnimation({
    container: host.value,
    renderer: 'svg',
    rendererSettings: {
      // Frame the complete portrait, including hair, ears and beard, with room for the idle motion.
      viewBoxSize: props.portrait ? '93 21 154 219' : undefined,
      preserveAspectRatio: 'xMidYMid meet',
    },
    loop: !props.still,
    autoplay: !props.still && !matchMedia('(prefers-reduced-motion: reduce)').matches,
    path: `${import.meta.env.BASE_URL}brand/${props.portrait ? 'aristotle-portrait.json' : 'aristotle-idle.json'}`,
  });
});
onUnmounted(() => {
  unmounted = true;
  animation?.destroy();
});
</script>
<template>
  <span class="aristotle-art" :class="{ full: !portrait }" aria-hidden="true"
    ><span ref="host"
  /></span>
</template>
<style scoped>
.aristotle-art {
  display: block;
  width: 80px;
  height: 110px;
  pointer-events: none;
  overflow: hidden;
}
.aristotle-art > span {
  display: block;
  width: 100%;
  height: 100%;
}
.aristotle-art.full {
  width: 140px;
  height: 196px;
}
.aristotle-art.full > span {
  width: 100%;
  height: 100%;
  transform: none;
}
</style>
