# Occupancy transitions only. The first reading establishes a baseline.
sensor = input("sensor", "occupancy")
targets = inputs("targets", "power.on", "power.off")
on(occupied(sensor), lambda event: [power(t, "on") for t in targets])
on(unoccupied(sensor), lambda event: [power(t, "off") for t in targets])
