# Pair one button's long press with a preset. Short releases use button-power.
button = input("button", "switch")
targets = inputs("targets", "power.on", "brightness.set", "color.temperature")
level = parameter("brightness")
temperature = parameter("kelvin")

def preset(event):
    actions = []
    for target in targets:
        actions.append(power(target, "on"))
        actions.append(brightness(target, level))
        if temperature == "warmest":
            actions.append(warmest_colour_temperature(target))
        else:
            actions.append(colour_temperature(target, temperature))
    return actions

on(long_press(button), preset)
