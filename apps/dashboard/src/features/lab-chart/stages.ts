import type { LabChartRoom } from '../../api/types';

// Kept apart from scene.ts so labels never pull in three.js.
export const STAGE_LABEL: Record<LabChartRoom['stage'], string> = {
  grounding: 'Grounding',
  hypotheses: 'Hypotheses',
  experimentation: 'Experimentation',
  validation: 'Validation',
};
