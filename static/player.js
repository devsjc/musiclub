// Plays the songs: each .play link plays or pauses its song, and the .deck shows
// and does the same for the loaded one. Without this, the links open the audio.
(() => {
  const deck = document.querySelector('.deck');
  const links = document.querySelectorAll('a.play');
  if (!deck || !links.length) return;

  const audio = new Audio();
  audio.preload = 'none';
  const title = deck.querySelector('.title');
  let loaded;

  const load = (link) => {
    loaded = link;
    audio.src = link.href; // stops any other song
    title.textContent = link.dataset.song;
  };
  const toggle = () => (audio.paused ? audio.play().catch(() => {}) : audio.pause()); // see onerror
  const update = () => {
    deck.ariaPressed = !audio.paused;
    for (const link of links) {
      const playing = link === loaded && !audio.paused;
      link.classList.toggle('playing', playing);
      link.ariaLabel = link.title = playing ? 'Pause' : 'Play';
    }
  };
  audio.onplay = audio.onpause = update;
  audio.onended = () => { audio.pause(); update(); };
  audio.onerror = () => {
    audio.pause();
    title.textContent = `Couldn't play ${loaded.dataset.song}`;
    loaded = undefined; // so its Play button tries again
    update();
  };

  for (const link of links) {
    link.onclick = (event) => {
      event.preventDefault();
      if (link !== loaded) load(link);
      toggle();
    };
  }
  deck.onclick = toggle;
  deck.hidden = false; // CSS keeps its space until a song is played
})();
