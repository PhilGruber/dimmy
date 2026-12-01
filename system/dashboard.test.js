const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

test('dashboard updates devices with punctuation in their names', () => {
    const elements = new Map();
    const irButtons = ['power', 'mute'].map(command => ({
        dataset: { device: 'remote/room:1', command },
        style: {},
    }));
    const firstBlind = 'Schlafzimmer-Rollo';
    const secondBlind = 'zigbee/bedroom:2 [blind]';
    const scalePanels = [firstBlind, secondBlind].map((device, index) => {
        const value = { textContent: '--' };
        return {
            dataset: { device, control: 'position', min: '0', max: index === 0 ? '100' : '80' },
            querySelector(selector) {
                assert.equal(selector, '.scale-value');
                return value;
            },
        };
    });
    const document = {
        querySelectorAll(selector) {
            if (selector === '.panel-scale') return scalePanels;
            assert.equal(selector, '.ir-command');
            return irButtons;
        },
        getElementById(id) {
            if (!elements.has(id)) elements.set(id, { id, text: '' });
            return elements.get(id);
        },
    };
    let refresh;
    const posts = [];
    function $(element) {
        if (element === document) return { ready(callback) { callback(); } };
        if (typeof element === 'string') {
            assert.equal(element, '#add-rule-button');
            return { click() {} };
        }
        return {
            length: 1,
            text(value) { element.text = value; return this; },
            addClass() { return this; },
            removeClass() { return this; },
        };
    }
    const name = 'cbus/lighting:living.room [lamp]';
    const readings = {
        'remote/room:1': { Type: 'IRControl', last_command: 'power' },
        [name]: { Type: 'light', brightness: 50.5 },
        'CBUS Light': { Type: 'light', brightness: 40 },
        'Wohnzimmer-Licht': { Type: 'light', value: 0 },
        'Legacy group': { Type: 'light', value: 42.6 },
        'Unknown light': { Type: 'light' },
        'Invalid light': { Type: 'light', brightness: 'invalid' },
        'Zero light': { Type: 'light', brightness: 0, value: 70 },
        'sensor/room:1': {
            Type: 'sensor',
            Values: { temperature: { value: 21.4, LastChanged: new Date().toISOString(), History: [] } },
        },
        [firstBlind]: { Type: 'sensor', Controls: [{ Name: 'position', Type: 'scale', Value: 0 }] },
        [secondBlind]: { Type: 'sensor', Controls: [{ Name: 'position', Type: 'scale', Value: '75' }] },
        'plug/room:1': { Type: 'plug', value: 1 },
    };
    $.get = (url, data, callback) => { assert.equal(url, '/api/status'); callback(readings); };
    $.post = (url, data) => posts.push({ url, data: JSON.parse(data) });
    const context = { $, document, setInterval(callback) { refresh = callback; } };
    vm.createContext(context);
    vm.runInContext(fs.readFileSync(__dirname + '/../html/assets/dashboard.js', 'utf8'), context);
    refresh();
    assert.equal(irButtons[0].style.backgroundColor, '#bf616a');
    assert.equal(irButtons[1].style.backgroundColor, '');
    readings['remote/room:1'].last_command = 'mute';
    refresh();
    assert.equal(irButtons[0].style.backgroundColor, '');
    assert.equal(irButtons[1].style.backgroundColor, '#bf616a');
    readings['remote/room:1'].last_command = '';
    refresh();
    assert.equal(irButtons[1].style.backgroundColor, '');
    assert.equal(elements.get('value_' + name).text, '51%');
    assert.equal(elements.get('value_CBUS Light').text, '40%');
    assert.equal(elements.get('value_Wohnzimmer-Licht').text, '0%');
    assert.equal(elements.get('value_Legacy group').text, '43%');
    assert.equal(elements.get('value_Unknown light').text, '--');
    assert.equal(elements.get('value_Invalid light').text, '--');
    assert.equal(elements.get('value_Zero light').text, '0%');
    assert.equal(elements.get('sensor/room:1_temperature').text, 21.4);
    assert.equal(elements.get('value_plug/room:1').text, 'on');
    context.switchDevice(name, '', '+10');
    assert.deepEqual(posts[0], {
        url: '/api/switch', data: { device: name, key: '', value: '+10', duration: 1 },
    });

    assert.equal(String(scalePanels[0].querySelector('.scale-value').textContent), '0');
    assert.equal(String(scalePanels[1].querySelector('.scale-value').textContent), '75');
    const clickScale = (index, action) => context.switchScaleControl({
        closest(selector) {
            assert.equal(selector, '.panel-scale');
            return scalePanels[index];
        },
    }, action);
    clickScale(0, 'max');
    clickScale(0, -10);
    clickScale(1, 10);
    clickScale(1, 'min');
    assert.deepEqual(posts.slice(1).map(post => post.data), [
        { device: firstBlind, key: 'position', value: '100', duration: 1 },
        { device: firstBlind, key: 'position', value: '0', duration: 1 },
        { device: secondBlind, key: 'position', value: '80', duration: 1 },
        { device: secondBlind, key: 'position', value: '0', duration: 1 },
    ]);
    readings[secondBlind].Controls[0].Value = null;
    refresh();
    assert.equal(scalePanels[1].querySelector('.scale-value').textContent, '--');
    clickScale(1, -10);
    assert.equal(posts.length, 5);
});
