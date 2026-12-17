import { defineAsyncComponent } from 'vue';

// The viewers carry the scientific file readers; load them when a file opens.
export const ArtifactViewer = defineAsyncComponent(() => import('./ArtifactViewer.vue'));
