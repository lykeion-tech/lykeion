'use client';

import { Pause, Play } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

const REDUCED_MOTION = '(prefers-reduced-motion: reduce)';

// The hero's recording of the real dashboard (made by `npm run web:record-hero`).
// It sits in the frame the screenshot demo used, so the hero keeps its size.
export default function HeroVideo() {
  const video = useRef<HTMLVideoElement>(null);
  // The poster shows until the page decides: the video plays and loops unless the
  // visitor asked the OS for less motion, then it waits for the Play button.
  const [playing, setPlaying] = useState(false);
  useEffect(() => {
    const v = video.current;
    if (!v) return;
    const motion = window.matchMedia(REDUCED_MOTION);
    if (!motion.matches) void v.play().catch(() => {});
    const onChange = (e: MediaQueryListEvent) => { if (e.matches) v.pause(); };
    motion.addEventListener('change', onChange);
    return () => motion.removeEventListener('change', onChange);
  }, []);
  const toggle = () => {
    const v = video.current;
    if (!v) return;
    if (v.paused) void v.play().catch(() => {});
    else v.pause();
  };
  return <section className="dashboard-shell" aria-label="Lykeion dashboard: studies moving through their stages">
    <div className="dashboard-viewport">
      {/* No autoPlay attribute: the effect above starts it, so reduced-motion visitors never see it move. */}
      <video ref={video} className="hero-video" muted loop playsInline preload="metadata" poster="/demo-videos/hero-study.webp"
        width={1920} height={1200} aria-hidden="true" onPlay={() => setPlaying(true)} onPause={() => setPlaying(false)}>
        <source src="/demo-videos/hero-study.webm" type="video/webm"/>
        <source src="/demo-videos/hero-study.mp4" type="video/mp4"/>
      </video>
      <button className="hero-video-toggle" type="button" onClick={toggle} aria-label={playing ? 'Pause video' : 'Play video'} title={playing ? 'Pause video' : 'Play video'}>
        {playing ? <Pause size={16} aria-hidden="true"/> : <Play size={16} aria-hidden="true"/>}
      </button>
    </div>
  </section>;
}
