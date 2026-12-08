// Arrows and a button per card for each .carousel. The cards swipe and snap
// without this; no browser but Chromium can yet draw the buttons in CSS.
for (const list of document.querySelectorAll('.carousel')) {
  const cards = [...list.children];
  if (cards.length < 2) continue;

  const button = (parent, className, label, onclick) => {
    const b = Object.assign(document.createElement('button'), { type: 'button', className, title: label, onclick });
    b.setAttribute('aria-label', label);
    return parent.appendChild(b);
  };
  // How far the middle of a card is from the middle of the carousel.
  const offset = (card) => {
    const c = card.getBoundingClientRect(), l = list.getBoundingClientRect();
    return c.left + c.width / 2 - (l.left + l.width / 2);
  };
  const go = (i) => list.scrollBy({ left: offset(cards[i]) });
  let current = 0;

  const controls = document.createElement('div');
  controls.className = 'controls';
  const prev = button(controls, 'key prev', 'Previous song', () => go(current - 1));
  const stars = controls.appendChild(document.createElement('div'));
  const buttons = cards.map((_, i) => button(stars, '', `Song ${i + 1}`, () => go(i)));
  const next = button(controls, 'key next', 'Next song', () => go(current + 1));
  list.after(controls);

  const update = () => {
    const away = cards.map((card) => Math.abs(offset(card)));
    current = away.indexOf(Math.min(...away));
    cards.forEach((card, i) => card.classList.toggle('current', i === current)); // shows its buttons
    buttons.forEach((b, i) => b.setAttribute('aria-current', i === current));
    prev.disabled = current === 0;
    next.disabled = current === cards.length - 1;
    // Keep the current star in view when there are too many to fit.
    const d = buttons[current].getBoundingClientRect(), n = stars.getBoundingClientRect();
    stars.scrollLeft += Math.min(0, d.left - n.left) + Math.max(0, d.right - n.right);
  };
  list.addEventListener('scroll', update, { passive: true });
  addEventListener('resize', update);
  update();
}
