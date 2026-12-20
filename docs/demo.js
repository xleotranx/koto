const demo = document.querySelector('.demo');
const examples = [
  {
    title: 'Draft pasted into Koto',
    intro: 'Hi Maya,',
    text: 'I just wanted to check if you could possibly send the slides by Friday.',
    action: 'Rewrite',
    result: 'Could you send the slides by Friday?',
    note: 'Copy the suggestion and paste it into your draft.'
  },
  {
    title: 'API response',
    text: '{"project":"Koto","ready":true,"tasks":3}',
    action: 'Format JSON',
    result: '{\n  "project": "Koto",\n  "ready": true,\n  "tasks": 3\n}',
    note: 'Koto formats JSON locally, even offline.'
  },
  {
    title: 'Meeting notes',
    intro: 'Next steps',
    text: 'Send the slides to Maya by Friday',
    action: 'Pin as task',
    note: 'Choose Add to Tasks on your next selection to grow the list.'
  }
];

const choices = demo.querySelectorAll('.choices button');
const action = demo.querySelector('.pill');
const sample = demo.querySelector('.sample');
let current = 0;
let showingResult = false;

function render() {
  const example = examples[current];
  const task = showingResult && current === 2;
  const rewrite = current === 0;
  demo.querySelector('.caption').textContent = task ? 'Tasks' :
    showingResult && !rewrite ? 'Koto · ' + example.action : example.title;
  demo.querySelector('.intro').textContent = example.intro && !task ? example.intro : '';
  sample.classList.toggle('code-sample', current === 1);
  sample.replaceChildren();
  if (rewrite && showingResult) {
    const original = document.createElement('mark');
    original.textContent = example.text;
    sample.append(original);
    const popup = document.createElement('div');
    popup.className = 'suggestion';
    const heading = document.createElement('strong');
    heading.textContent = 'Koto suggestion';
    popup.append(heading);
    sample.append(popup);
  }
  const output = sample.querySelector('.suggestion') || sample;
  const line = document.createElement(task ? 'label' : showingResult ? 'span' : 'mark');
  if (task) {
    const checkbox = document.createElement('input');
    checkbox.type = 'checkbox';
    line.append(checkbox);
  }
  line.append(showingResult && example.result || example.text);
  output.append(line);
  if (showingResult && example.result) {
    const copy = document.createElement('button');
    copy.type = 'button';
    copy.className = 'copy-result';
    copy.textContent = 'Copy';
    copy.addEventListener('click', async () => {
      try {
        await navigator.clipboard.writeText(example.result);
        copy.textContent = 'Copied';
      } catch {
        window.getSelection().selectAllChildren(line);
        copy.textContent = 'Press Ctrl+C or ⌘C';
      }
    });
    output.append(copy);
  }
  action.querySelector('span').textContent = showingResult ? 'Try again' : example.action;
  demo.querySelector('.hint').textContent = showingResult ? example.note : 'Click “' + example.action + '” to try the demo';
  choices.forEach((button, index) => button.setAttribute('aria-pressed', index === current));
}

choices.forEach((button, index) => button.addEventListener('click', () => {
  current = index;
  showingResult = false;
  render();
}));
action.addEventListener('click', () => {
  showingResult = !showingResult;
  render();
});
render();
demo.classList.add('interactive');
