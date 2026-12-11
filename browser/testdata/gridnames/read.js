(() => {
  const props = ['grid-row-start', 'grid-row-end', 'grid-column-start', 'grid-column-end', 'grid-row', 'grid-column', 'grid-area',
    'grid-template-areas', 'grid-template-rows', 'grid-template', 'grid', 'container-name', 'container'];
  return [...document.body.children].filter(e => e.tagName == 'DIV').map(e => {
    const c = getComputedStyle(e);
    return e.getAttribute('style') + '\n' + props.map(p => '  ' + p + ': ' + c.getPropertyValue(p)).join('\n');
  }).join('\n') + '\n';
})()
