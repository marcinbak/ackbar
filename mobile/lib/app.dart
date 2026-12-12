import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'core/navigation/session_navigator.dart';
import 'core/theme/app_theme.dart';
import 'features/main_navigation_shell.dart';

/// Root application widget configuring Ackbar dark theme and shell routing.
class AckbarApp extends ConsumerStatefulWidget {
  const AckbarApp({super.key});

  @override
  ConsumerState<AckbarApp> createState() => _AckbarAppState();
}

class _AckbarAppState extends ConsumerState<AckbarApp>
    with WidgetsBindingObserver {
  int _deepLinkSeq = 0;

  @override
  void initState() {
    super.initState();
    // Register before MaterialApp so warm deep links are intercepted before
    // _WidgetsAppState strips uri.host or pushes a duplicate root shell.
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  bool _enqueueDeepLink(String location) {
    if (location.isEmpty || location == '/') {
      return false;
    }
    ref.read(pendingDeepLinkProvider.notifier).state = (
      seq: ++_deepLinkSeq,
      route: location,
    );
    return true;
  }

  @override
  Future<bool> didPushRouteInformation(RouteInformation routeInformation) {
    final location = routeInformation.uri.toString();
    if (_enqueueDeepLink(location)) {
      return Future.value(true);
    }
    return super.didPushRouteInformation(routeInformation);
  }

  @override
  Future<bool> didPushRoute(String route) {
    if (_enqueueDeepLink(route)) {
      return Future.value(true);
    }
    return super.didPushRoute(route);
  }

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'Ackbar',
      debugShowCheckedModeBanner: false,
      theme: AppTheme.darkTheme,
      onGenerateInitialRoutes: (initialRoute) => [
        MaterialPageRoute(
          settings: const RouteSettings(name: '/'),
          builder: (_) => MainNavigationShell(initialRoute: initialRoute),
        ),
      ],
      onGenerateRoute: (settings) {
        return MaterialPageRoute(
          settings: settings,
          builder: (_) => MainNavigationShell(initialRoute: settings.name),
        );
      },
    );
  }
}
