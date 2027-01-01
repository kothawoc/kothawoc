cmake_minimum_required(VERSION 3.21)
project(kothawoc-app LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
find_package(Qt6 6.5 REQUIRED COMPONENTS Quick QuickControls2 Network)
qt_standard_project_setup(REQUIRES 6.5)
qt_policy(SET QTP0004 NEW)

# The version is kept in one place.
file(READ "${CMAKE_CURRENT_SOURCE_DIR}/../app/version.go" words)
string(REGEX MATCH "Version = \"([^\"]+)\"" found "${words}")
set(APP_VERSION "${CMAKE_MATCH_1}")
string(REGEX MATCH "Build   = ([0-9]+)" found "${words}")
set(APP_BUILD "${CMAKE_MATCH_1}")
set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS ../app/version.go)

# The core, built by "make core".
set(CORE_DIR "" CACHE PATH "folder with libkothawoc.so and libkothawoc.h")
add_library(core SHARED IMPORTED)
set_target_properties(core PROPERTIES
    IMPORTED_LOCATION "${CORE_DIR}/libkothawoc.so"
    IMPORTED_NO_SONAME TRUE
    INTERFACE_INCLUDE_DIRECTORIES "${CORE_DIR}")

qt_add_executable(kothawoc-app main.cpp core.cpp core.h coretexts.cpp coretexts.h screenview.cpp screenview.h rich.cpp rich.h theme.cpp theme.h language.cpp language.h)
qt_add_qml_module(kothawoc-app URI Kothawoc VERSION 1.0
    QML_FILES
        qml/Main.qml qml/DevicesPage.qml qml/PairPage.qml qml/MailPage.qml
        qml/AccountPage.qml qml/TunnelPage.qml qml/PortsPage.qml qml/ElsewherePage.qml qml/DeletedPage.qml qml/CollectionsPage.qml qml/RemotePage.qml qml/WatchPage.qml qml/Pad.qml qml/TouchScreen.qml qml/KeyRows.qml qml/NotesPage.qml qml/AppsPage.qml qml/TextsPage.qml qml/ShareRow.qml qml/DevicePage.qml qml/PeoplePage.qml qml/PersonPage.qml qml/TalkPage.qml qml/FeedPage.qml qml/AskPage.qml qml/PostCard.qml qml/ThreadPage.qml qml/ComposePage.qml qml/GroupsPage.qml qml/GroupPage.qml qml/EditGroupPage.qml qml/MePage.qml qml/SettingsPage.qml qml/Note.qml qml/Thumb.qml qml/Card.qml qml/Tick.qml qml/Rows.qml qml/LicencesPage.qml qml/Editor.qml qml/FileList.qml qml/Chosen.qml qml/DropFiles.qml qml/VideoView.qml)
# The translations; i18n.sh updates them.
find_program(LRELEASE NAMES lrelease lrelease-qt6 HINTS /usr/lib/qt6/bin /usr/lib64/qt6/bin NO_CMAKE_FIND_ROOT_PATH)
if(LRELEASE)
    file(GLOB TEXTS CONFIGURE_DEPENDS "${CMAKE_CURRENT_SOURCE_DIR}/i18n/*.ts")
    foreach(ts ${TEXTS})
        get_filename_component(name "${ts}" NAME_WE)
        add_custom_command(OUTPUT "${CMAKE_CURRENT_BINARY_DIR}/i18n/${name}.qm" DEPENDS "${ts}"
            COMMAND ${CMAKE_COMMAND} -E make_directory "${CMAKE_CURRENT_BINARY_DIR}/i18n"
            COMMAND ${CMAKE_COMMAND} -E env --unset=LD_LIBRARY_PATH "${LRELEASE}" -silent "${ts}" -qm "${CMAKE_CURRENT_BINARY_DIR}/i18n/${name}.qm")
        list(APPEND TRANSLATED "${CMAKE_CURRENT_BINARY_DIR}/i18n/${name}.qm")
    endforeach()
    qt_add_resources(kothawoc-app translations PREFIX / BASE "${CMAKE_CURRENT_BINARY_DIR}" FILES ${TRANSLATED})
else()
    message(WARNING "no lrelease (qt6-l10n-tools), so the window is in English only")
endif()

# The texts that have to come with the program.
file(GLOB LICENCES CONFIGURE_DEPENDS "${CMAKE_CURRENT_SOURCE_DIR}/../../LICENSES/*.txt")
qt_add_resources(kothawoc-app licences PREFIX /licences BASE "${CMAKE_CURRENT_SOURCE_DIR}/../../LICENSES" FILES ${LICENCES})
set_source_files_properties("${CMAKE_CURRENT_SOURCE_DIR}/../../LICENSE" PROPERTIES QT_RESOURCE_ALIAS kothawoc.txt)
qt_add_resources(kothawoc-app licence PREFIX /licences FILES "${CMAKE_CURRENT_SOURCE_DIR}/../../LICENSE")
target_link_libraries(kothawoc-app PRIVATE Qt6::Quick Qt6::QuickControls2 Qt6::Network core)

# For the tray, and desktop styles.
if(NOT ANDROID)
    find_package(Qt6 REQUIRED COMPONENTS Widgets)
    target_link_libraries(kothawoc-app PRIVATE Qt6::Widgets)
    set_target_properties(kothawoc-app PROPERTIES BUILD_WITH_INSTALL_RPATH TRUE INSTALL_RPATH "$ORIGIN;$ORIGIN/../lib/kothawoc;$ORIGIN/../lib")
endif()

if(ANDROID)
    qt_target_qml_sources(kothawoc-app QML_FILES qml/PhonePicker.qml qml/PhoneColours.qml)
    set_target_properties(kothawoc-app PROPERTIES
        QT_ANDROID_PACKAGE_SOURCE_DIR "${PACKAGE_DIR}"
        QT_ANDROID_EXTRA_LIBS "${CORE_DIR}/libkothawoc.so"
        QT_ANDROID_MIN_SDK_VERSION 28
        QT_ANDROID_TARGET_SDK_VERSION 34
        QT_ANDROID_VERSION_CODE ${APP_BUILD}
        QT_ANDROID_VERSION_NAME "${APP_VERSION}")
endif()
target_compile_definitions(kothawoc-app PRIVATE APP_VERSION="${APP_VERSION}")

# Reading QR codes needs a camera. Without these, codes can be pasted.
find_package(Qt6 QUIET COMPONENTS Multimedia)
set(ZXING_SOURCE "" CACHE PATH "source of ZXing-C++, if it is not installed")
if(ZXING_SOURCE)
    set(BUILD_SHARED_LIBS OFF)
    set(ZXING_READERS ON)
    set(ZXING_WRITERS OFF)
    add_subdirectory("${ZXING_SOURCE}/core" zxing EXCLUDE_FROM_ALL)
    set(ZXing_FOUND TRUE)
else()
    find_package(ZXing QUIET)
endif()
if(Qt6Multimedia_FOUND AND ZXing_FOUND)
    target_sources(kothawoc-app PRIVATE scanner.cpp scanner.h)
    qt_target_qml_sources(kothawoc-app QML_FILES qml/ScanView.qml)
    target_link_libraries(kothawoc-app PRIVATE Qt6::Multimedia ZXing::ZXing)
    target_compile_definitions(kothawoc-app PRIVATE HAVE_SCANNER)
    add_executable(scan-test EXCLUDE_FROM_ALL tests/scan.cpp scanner.cpp scanner.h)
    target_link_libraries(scan-test PRIVATE Qt6::Multimedia ZXing::ZXing)
else()
    message(STATUS "No Qt Multimedia or ZXing: building without the camera")
endif()

if(NOT ANDROID)
    qt_add_executable(editor-test EXCLUDE_FROM_ALL tests/editor.cpp rich.cpp rich.h)
    target_link_libraries(editor-test PRIVATE Qt6::Quick)
    qt_add_executable(coretexts-test EXCLUDE_FROM_ALL tests/coretexts.cpp coretexts.cpp coretexts.h)
    target_link_libraries(coretexts-test PRIVATE Qt6::Core)
endif()
