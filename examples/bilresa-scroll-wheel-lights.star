# Bind each group by function. The definition has no device or endpoint IDs.
targets = inputs("targets", "power.on")

def preset(level, warm):
    return [action for t in targets for action in [
        power(t, "on"), brightness(t, level),
        warmest_colour_temperature(t) if warm else colour_temperature(t, 4000),
    ]]

def group(name, adjust, amount):
    up = input(name + "_up", "switch")
    down = input(name + "_down", "switch")
    button = input(name + "_button", "switch")
    on(single_press(button), lambda event: [toggle(t) for t in targets])
    on(double_press(button), lambda event: preset(1, True))
    on(long_press(button), lambda event: preset(100, False))
    on(wheel_step(up, down), lambda event: [adjust(t, event.steps * amount) for t in targets])

group("colour", adjust_colour, 12)
group("temperature", adjust_colour_temperature, 150)
group("brightness", adjust_brightness, 5)
