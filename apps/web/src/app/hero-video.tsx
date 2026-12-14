'use client';

import { Pause, Play } from 'lucide-react';
import { useRef, useState } from 'react';

// The hero's recording of the real dashboard (made by `npm run web:record-hero`).
// It sits in the frame the screenshot demo used, so the hero keeps its size.
export default function HeroVideo() {
  const video = useRef<HTMLVideoElement>(null);
  // Plays and loops for everyone; the button lets a visitor stop it.
  const [playing, setPlaying] = useState(true);
  const toggle = () => {
    const v = video.current;
    if (!v) return;
    if (v.paused) void v.play().catch(() => {});
    else v.pause();
  };
  return <section className="dashboard-shell" aria-label="Lykeion dashboard: studies moving through their stages">
    <div className="dashboard-viewport">
      <video ref={video} className="hero-video" autoPlay muted loop playsInline preload="auto" poster="/demo-videos/hero-study.webp"
        width={1920} height={1200} aria-hidden="true" onPlay={() => setPlaying(true)} onPause={() => setPlaying(false)}
        onCanPlay={(e) => setPlaying(!e.currentTarget.paused)}>
        <source src="/demo-videos/hero-study.webm" type="video/webm"/>
        <source src="/demo-videos/hero-study.mp4" type="video/mp4"/>
      </video>
      <button className="hero-video-toggle" type="button" onClick={toggle} aria-label={playing ? 'Pause video' : 'Play video'} title={playing ? 'Pause video' : 'Play video'}>
        {playing ? <Pause size={16} aria-hidden="true"/> : <Play size={16} aria-hidden="true"/>}
      </button>
    </div>
  </section>;
}
