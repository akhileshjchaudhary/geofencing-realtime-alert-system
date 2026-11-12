interface GettingStartedProps {
  hasGeofence: boolean;
  hasVehicle: boolean;
  hasLocation: boolean;
  onCreateGeofence: () => void;
  onRegisterVehicle: () => void;
  onMoveVehicle: () => void;
  onDismiss: () => void;
}

export function GettingStarted({
  hasGeofence,
  hasVehicle,
  hasLocation,
  onCreateGeofence,
  onRegisterVehicle,
  onMoveVehicle,
  onDismiss,
}: GettingStartedProps) {
  const steps = [
    { label: 'Draw a geofence on the map', done: hasGeofence, enabled: true, onClick: onCreateGeofence },
    { label: 'Register a vehicle', done: hasVehicle, enabled: true, onClick: onRegisterVehicle },
    { label: 'Move the vehicle on the map', done: hasLocation, enabled: hasVehicle, onClick: onMoveVehicle },
  ];
  const nextStep = steps.findIndex((step) => !step.done);

  return (
    <section className="guide" aria-label="Getting started">
      <div className="card__header">
        <h2>Get started in 3 steps</h2>
        <button className="toast__close" onClick={onDismiss} aria-label="Hide getting started">
          ×
        </button>
      </div>
      <ol className="guide__steps">
        {steps.map((step, index) => (
          <li key={step.label}>
            <button
              className={`guide__step ${step.done ? 'guide__step--done' : ''} ${index === nextStep ? 'guide__step--next' : ''}`}
              disabled={step.done || !step.enabled}
              onClick={step.onClick}
            >
              <span className="guide__number" aria-hidden="true">
                {step.done ? '✓' : index + 1}
              </span>
              {step.label}
            </button>
          </li>
        ))}
      </ol>
    </section>
  );
}
