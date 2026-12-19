import { Platform, StyleSheet, Text, View } from 'react-native';
import MapView, { Marker, Polygon, Polyline } from 'react-native-maps';

import { useDisplay, useTelemetry } from '../monitor/hooks';
import type { Fence, LatLon } from '../protocol/messages';
import { LOOK } from './look';

const point = ([latitude, longitude]: LatLon) => ({ latitude, longitude });

/** The part of the world that shows the whole fence, with some room around it. */
function regionOf(fence: Fence) {
  const lats = fence.inclusion.map(([lat]) => lat);
  const lons = fence.inclusion.map(([, lon]) => lon);
  const [south, north] = [Math.min(...lats), Math.max(...lats)];
  const [west, east] = [Math.min(...lons), Math.max(...lons)];
  return {
    latitude: (south + north) / 2,
    longitude: (west + east) / 2,
    latitudeDelta: (north - south) * 1.6,
    longitudeDelta: (east - west) * 1.6,
  };
}

/** Renders only when the fence changes. The parts that move look after themselves. */
export function FenceMap({ fence }: { fence: Fence }) {
  return (
    <MapView
      style={StyleSheet.absoluteFill}
      initialRegion={regionOf(fence)}
      // Real streets and places are toned down, so that nobody takes this for a real zone.
      mapType={Platform.OS === 'ios' ? 'mutedStandard' : 'standard'}
      showsPointsOfInterests={false}
      // North stays up, so that the arrow's angle on screen is the real heading.
      rotateEnabled={false}
      pitchEnabled={false}>
      <Polygon
        coordinates={fence.inclusion.map(point)}
        strokeColor="#1d4ed8"
        strokeWidth={3}
        fillColor="rgba(29, 78, 216, 0.10)"
      />
      {fence.exclusion.map((zone, i) => (
        <Polygon
          key={i}
          coordinates={zone.map(point)}
          strokeColor="#b91c1c"
          strokeWidth={3}
          fillColor="rgba(185, 28, 28, 0.25)"
        />
      ))}
      <Trail />
      <Drone />
    </MapView>
  );
}

function Trail() {
  const trail = useTelemetry((t) => t.trail);
  if (trail.length < 2) return null;
  return <Polyline coordinates={trail} strokeColor="#111827" strokeWidth={3} />;
}

function Drone() {
  const latest = useTelemetry((t) => t.latest);
  const look = LOOK[useDisplay()];
  if (!latest) return null;
  const heading = latest.heading_deg;
  return (
    <Marker
      coordinate={{ latitude: latest.lat, longitude: latest.lon }}
      anchor={{ x: 0.5, y: 0.5 }}
      title="Drone"
      description={look.label}>
      {/* collapsable: without it React Native drops this view, because it only does layout,
          and the map then centres the disc's corner of it: 56 points off to the side. */}
      <View collapsable={false} style={styles.marker} accessibilityLabel={`Drone, ${look.label}`}>
        <View style={[styles.disc, { backgroundColor: look.color }]}>
          {/* Marker's own rotation prop does nothing on Apple Maps, so the view is turned. */}
          {heading === null ? (
            <View style={styles.dot} />
          ) : (
            <View
              testID="heading-arrow"
              style={[styles.arrow, { transform: [{ rotate: `${heading}deg` }] }]}
            />
          )}
        </View>
        <View style={[styles.tag, { backgroundColor: look.color }]}>
          <Text style={styles.tagText}>{look.icon}</Text>
          <Text style={styles.tagText}>{look.label}</Text>
        </View>
      </View>
    </Marker>
  );
}

const styles = StyleSheet.create({
  // The disc is in the middle, so the middle of the view is where the drone is.
  marker: { width: 150, height: 96, alignItems: 'center', justifyContent: 'center' },
  disc: {
    width: 38,
    height: 38,
    borderRadius: 19,
    borderWidth: 3,
    borderColor: '#fff',
    alignItems: 'center',
    justifyContent: 'center',
  },
  arrow: {
    borderLeftWidth: 8,
    borderRightWidth: 8,
    borderBottomWidth: 18,
    borderLeftColor: 'transparent',
    borderRightColor: 'transparent',
    borderBottomColor: '#fff',
  },
  dot: { width: 10, height: 10, borderRadius: 5, backgroundColor: '#fff' },
  tag: {
    position: 'absolute',
    bottom: 2,
    flexDirection: 'row',
    gap: 4,
    paddingHorizontal: 8,
    paddingVertical: 2,
    borderRadius: 8,
  },
  tagText: { color: '#fff', fontSize: 12, fontWeight: '700' },
});
