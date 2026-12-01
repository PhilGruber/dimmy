// Device names are literal IDs and may contain CSS selector characters.
function dashboardElement(id) {
    return $(document.getElementById(id));
}

function timeToAge(time) {
    const now = new Date();
    let age = (now - time) / 1000;
    let ageStr = Math.round(age) + "s";
    if (age > 60) {
        age = age / 60;
        ageStr = Math.round(age) + "m";
        if (age > 60) {
            age = age / 60;
            ageStr = Math.round(age) + "h";
            if (age > 24) {
                age = age / 24;
                ageStr = Math.round(age) + "d";
            }
        }
    }
    return ageStr;
}

$(document).ready(function() {
    setInterval(function () {
        $.get('/api/status', null, function(data, status, jqXHR) {
            const now = new Date()
            updateScaleControls(data);
            for (const name in data) {

                if (data[name].Type === 'plug') {
                    dashboardElement("value_" + name).text(data[name].value ? "on" : "off");
                } else if (data[name].Type === 'IRControl') {
                    document.querySelectorAll('.ir-command').forEach(function(button) {
                        if (button.dataset.device === name) {
                            button.style.backgroundColor = button.dataset.command === data[name].last_command ? '#bf616a' : '';
                        }
                    });
                } else if (data[name].Type === 'sensor') {
                    for (let key in data[name].Values) {
                        const prec = (key === "temperature" ? 10 : 1);
                        const lastChange = new Date(data[name].Values[key].LastChanged);
                        const age = (now - lastChange) / 1000 / 60; // age in minutes
                        let value = data[name].Values[key].value;

                        if (data[name].Values[key].Since !== undefined && data[name].Values[key].Since !== null) {
                            value = timeToAge(new Date(data[name].Values[key].Since));
                        }

                        if (value === null) {
                            value = "--"
                        } else if (typeof value === 'number') {
                            value = Math.round(value * prec) / prec;
                        }

                        dashboardElement(`${name}_${key}`).text(value);

                        if (age > 60) {
                            dashboardElement(name + "_" + key).addClass('outdated');
                        } else {
                            dashboardElement(name + "_" + key).removeClass('outdated');
                        }

                        const historyLink = dashboardElement("history_link_" + name + "_" + key);
                        if (historyLink.length > 0 && isHistoryEnabled(data[name], key)) {
                            historyLink.removeClass("hidden");
                        }

                        if (data[name].Values[key].History != null && key === "temperature") {
                            let previousTime = new Date(lastChange.getTime() - 25 * 60 * 1000);
                            let trend = 0;
                            for (let i = data[name].Values[key].History.length - 1; i >= 0; i--) {
                                if (new Date(data[name].Values[key].History[i].Time) <= previousTime) {
                                    trend = data[name].Values[key].History[i].Value - data[name].Values[key].value;
                                    break;
                                }
                            }

                            let icon = "";
                            if (trend < -0.5) {
                                icon = "🔺";
                            } else if (trend > 0.5) {
                                icon = "🔻";
                            }

                            dashboardElement("trend_" + name + "_" + key).text(icon);
                        }

                    }
                } else {
                    const brightness = data[name].brightness ?? data[name].value;
                    dashboardElement("value_" + name).text(Number.isFinite(brightness) ? Math.round(brightness) + '%' : '--');
                }
            }
        }, "json");
    }, 1000);
    $("#add-rule-button").click(function () {
        addRule();
    });
});

function updateScaleControls(devices) {
    for (const panel of document.querySelectorAll('.panel-scale')) {
        const { device, control } = panel.dataset;
        let value = devices[device]?.Controls?.find(field => field.Name === control)?.Value;
        if (typeof value === 'string' && value.trim() !== '') {
            value = Number(value);
        }
        panel.querySelector('.scale-value').textContent = Number.isFinite(value) ? value : '--';
    }
}

function switchScaleControl(button, action) {
    const panel = button.closest('.panel-scale');
    const { device, control, min, max } = panel.dataset;
    const lower = Number(min);
    const upper = Number(max);
    let target = action === 'min' ? lower : upper;
    if (typeof action === 'number') {
        const current = Number(panel.querySelector('.scale-value').textContent);
        if (!Number.isFinite(current)) {
            return;
        }
        target = Math.max(lower, Math.min(upper, Math.round(current) + action));
    }
    switchDevice(device, control, target);
}

function switchDevice(device, control, value) {
    const data = {
        device: device,
        key: control,
        value: value.toString(),
        duration: 1,
    };
    $.post('/api/switch', JSON.stringify(data), null, 'json');
}

function addRule() {
    $.get('/rules/add-single-use', function (data) {
        $("#popup-content").html(data);
        $("#popup").show();
    }, "html");
}

function isHistoryEnabled(device, key) {
    if (!device || !device.Sensors) {
        return false;
    }
    const sensor = device.Sensors.find((s) => s.Name === key);
    if (!sensor) {
        return false;
    }
    if (sensor.History === true) {
        return true;
    }
    const history = device.Values?.[key]?.History;
    return Array.isArray(history) && history.length > 0;
}
