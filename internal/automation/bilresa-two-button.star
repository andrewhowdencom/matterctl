# Each button controls the same lights with a short press or a hold.
on_button = input("on_button", "switch")
off_button = input("off_button", "switch")
targets = inputs("targets", "power.on", "power.off", "brightness.set", "color.temperature")

def bright(event):
    return [action for light in targets for action in [
        power(light, "on"), brightness(light, 100), colour_temperature(light, 4000),
    ]]

def night(event):
    return [action for light in targets for action in [
        power(light, "on"), brightness(light, 1), warmest_colour_temperature(light),
    ]]

on(short_release(on_button), lambda event: [power(light, "on") for light in targets])
on(short_release(off_button), lambda event: [power(light, "off") for light in targets])
on(long_press(on_button), bright)
on(long_press(off_button), night)
