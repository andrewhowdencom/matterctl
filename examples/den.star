# Alternative combined example. Each source remains independent.
sensor = input("sensor", "occupancy")
up = input("up", "switch")
down = input("down", "switch")
button = input("button", "switch")
targets = inputs("targets", "power.on")

def daytime(event):
    return [action for t in targets for action in [
        power(t, "on"), brightness(t, 90), colour_temperature(t, 5000),
    ]]

on(occupied(sensor), daytime)
on(wheel_step(up, down), lambda event: [adjust_brightness(t, event.steps * 5) for t in targets])
on(short_release(button), lambda event: [toggle(t) for t in targets])
